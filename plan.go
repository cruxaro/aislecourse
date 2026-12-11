package aislecourse

import (
	"context"
	"errors"
	"fmt"
)

type Status string

const (
	Solved           Status = "solved"
	Infeasible       Status = "infeasible"
	AssignmentFailed Status = "assignment_failed"
	HorizonExhausted Status = "horizon_exhausted"
	BudgetExhausted  Status = "budget_exhausted"
	Canceled         Status = "canceled"
)

type Step struct {
	Cell     Cell `json:"cell"`
	Battery  int  `json:"battery"`
	Progress int  `json:"progress"`
}

// Charge records the arrival ticks of a contiguous sequence of charging waits.
type Charge struct {
	Cell  Cell `json:"cell"`
	From  int  `json:"from"`
	Until int  `json:"until"`
	Added int  `json:"added"`
}

type Route struct {
	Robot   string   `json:"robot"`
	Tasks   []string `json:"tasks"`
	Steps   []Step   `json:"steps"`
	Charges []Charge `json:"charges,omitempty"`
}

type Metrics struct {
	Makespan         int `json:"makespan"`
	TotalMoves       int `json:"total_moves"`
	TotalWaits       int `json:"total_waits"`
	ChargeTicks      int `json:"charge_ticks"`
	LowLevelExpanded int `json:"low_level_expanded"`
	LowLevelStates   int `json:"low_level_states"`
	CBSExpanded      int `json:"cbs_expanded"`
	Conflicts        int `json:"conflicts"`
}

type Result struct {
	Version    int     `json:"version"`
	Status     Status  `json:"status"`
	Message    string  `json:"message"`
	Assignment string  `json:"assignment"`
	Routes     []Route `json:"routes"`
	Metrics    Metrics `json:"metrics"`
}

// Options bounds recorded low-level states and expanded CBS nodes. A zero
// field uses its default. Both budgets are shared across the whole plan.
type Options struct {
	MaxLowStates int
	MaxCBSNodes  int
}

const (
	maxLowStates     = 500_000
	maxCBSNodes      = 8192
	maxConstraints   = 160
	defaultLowStates = 150_000
	defaultCBSNodes  = 1200
)

func (o Options) defaults() (Options, error) {
	if o.MaxLowStates == 0 {
		o.MaxLowStates = defaultLowStates
	}
	if o.MaxCBSNodes == 0 {
		o.MaxCBSNodes = defaultCBSNodes
	}
	if o.MaxLowStates < 1 || o.MaxLowStates > maxLowStates || o.MaxCBSNodes < 1 || o.MaxCBSNodes > maxCBSNodes {
		return Options{}, errors.New("work limits must be 1..500000 low-level states and 1..8192 CBS nodes")
	}
	return o, nil
}

var errBudget = errors.New("planner work budget exhausted")

type search struct {
	ctx     context.Context
	world   *world
	options Options
	result  Result
}

func (p *search) retain() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if p.result.Metrics.LowLevelStates == p.options.MaxLowStates {
		return fmt.Errorf("low-level state limit: %w", errBudget)
	}
	p.result.Metrics.LowLevelStates++
	return nil
}

// Plan validates the input, assigns tasks, and searches for collision-free
// routes. Planning failures are returned as statuses. Invalid input or an
// internally inconsistent route returns an error.
func Plan(ctx context.Context, scenario Scenario, options Options) (Result, error) {
	if err := scenario.Validate(); err != nil {
		return Result{}, err
	}
	options, err := options.defaults()
	if err != nil {
		return Result{}, err
	}
	p := &search{
		ctx: ctx, options: options,
		result: Result{Version: 1, Assignment: "fixed", Routes: []Route{}},
	}
	for _, task := range scenario.Tasks {
		if task.Robot == "" {
			p.result.Assignment = "heuristic"
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return p.stopped(err)
	}
	p.world = newWorld(scenario)
	for _, robot := range scenario.Robots {
		if p.world.isBlocked(p.world.index(robot.Start), 0) {
			return p.verdict(Infeasible, fmt.Sprintf("robot %s starts in a cell blocked at tick 0", robot.ID)), nil
		}
	}
	assignments, outcome, msg, err := p.assign()
	if err != nil {
		return p.stopped(err)
	}
	if outcome != "" {
		return p.verdict(outcome, msg), nil
	}
	paths, err := p.solve(assignments)
	if err != nil {
		return p.stopped(err)
	}
	if paths == nil {
		return p.verdict(HorizonExhausted,
			"no collision-free plan for this task assignment and order within the requested horizon"), nil
	}
	p.reportRoutes(paths, assignments)
	result := p.verdict(Solved, "collision-free plan found for all assigned jobs")
	if err := Verify(scenario, result); err != nil {
		return Result{}, fmt.Errorf("internal route verification failed: %w", err)
	}
	return result, nil
}

func (p *search) verdict(status Status, message string) Result {
	p.result.Status, p.result.Message = status, message
	return p.result
}

func (p *search) stopped(err error) (Result, error) {
	switch {
	case errors.Is(err, context.Canceled):
		return p.verdict(Canceled, "planning was canceled"), nil
	case errors.Is(err, context.DeadlineExceeded):
		return p.verdict(BudgetExhausted, "planning reached the time limit"), nil
	case errors.Is(err, errBudget):
		return p.verdict(BudgetExhausted, err.Error()), nil
	default:
		return Result{}, err
	}
}

func (p *search) reportRoutes(paths [][]searchState, assignments [][]int) {
	s := p.world.scenario
	metrics := &p.result.Metrics
	for _, path := range paths {
		metrics.Makespan = max(metrics.Makespan, len(path)-1)
	}
	for i, path := range paths {
		r := Route{
			Robot: s.Robots[i].ID, Tasks: make([]string, 0, len(assignments[i])),
			Steps: make([]Step, 0, metrics.Makespan+1),
		}
		for _, index := range assignments[i] {
			r.Tasks = append(r.Tasks, s.Tasks[index].ID)
		}
		for tick := 0; tick <= metrics.Makespan; tick++ {
			if tick < len(path) {
				state := path[tick]
				r.Steps = append(r.Steps, Step{p.world.cell(state.cell), state.battery, state.progress})
			} else {
				last := r.Steps[len(r.Steps)-1]
				cell := p.world.index(last.Cell)
				last.Battery, _ = p.world.nextBattery(cell, cell, last.Battery, s.Robots[i].Capacity)
				r.Steps = append(r.Steps, last)
			}
			if tick == 0 {
				continue
			}
			old, next := r.Steps[tick-1], r.Steps[tick]
			if old.Cell == next.Cell {
				metrics.TotalWaits++
				if next.Battery > old.Battery {
					metrics.ChargeTicks++
					waits := len(r.Charges)
					if waits > 0 && r.Charges[waits-1].Until == tick && r.Charges[waits-1].Cell == next.Cell {
						r.Charges[waits-1].Until++
						r.Charges[waits-1].Added++
					} else {
						r.Charges = append(r.Charges, Charge{next.Cell, tick, tick + 1, 1})
					}
				}
			} else {
				metrics.TotalMoves++
			}
		}
		p.result.Routes = append(p.result.Routes, r)
	}
}
