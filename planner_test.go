package aislecourse_test

import (
	"context"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orivstelq/aislecourse"
)

type cell = aislecourse.Cell

func base(width, height, horizon int) aislecourse.Scenario {
	return aislecourse.Scenario{Version: 1, Width: width, Height: height, Horizon: horizon}
}

func run(t testing.TB, s aislecourse.Scenario, options aislecourse.Options) aislecourse.Result {
	t.Helper()
	r, err := aislecourse.Plan(context.Background(), s, options)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == aislecourse.Solved {
		if err := aislecourse.Verify(s, r); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func TestConflictSplitAndBlockedAisle(t *testing.T) {
	left, right := cell{X: 0, Y: 0}, cell{X: 2, Y: 0}
	s := base(3, 2, 9)
	s.Walls = []cell{{X: 0, Y: 1}, {X: 2, Y: 1}}
	s.Robots = []aislecourse.Robot{
		{ID: "A", Start: left, Battery: 8, Capacity: 8}, {ID: "B", Start: right, Battery: 8, Capacity: 8},
	}
	s.Tasks = []aislecourse.Task{
		{ID: "A-delivery", Pickup: left, Drop: right, Robot: "A"},
		{ID: "B-delivery", Pickup: right, Drop: left, Robot: "B"},
	}
	r := run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Solved || r.Metrics.Conflicts == 0 {
		t.Fatalf("expected conflict-resolving detour: %+v", r)
	}
	r2 := run(t, s, aislecourse.Options{})
	if !reflect.DeepEqual(r, r2) {
		t.Fatal("identical planning inputs produced different reports")
	}
	s.Walls = append(s.Walls, cell{X: 1, Y: 1})
	r = run(t, s, aislecourse.Options{MaxCBSNodes: 8})
	if r.Status != aislecourse.BudgetExhausted {
		t.Fatalf("hard closed-corridor search should hit its deliberate CBS budget: %+v", r)
	}
	s.Horizon = 4
	r = run(t, s, aislecourse.Options{})
	if referenceJoint(s) || r.Status != aislecourse.HorizonExhausted {
		t.Fatalf("bounded closed corridor should prove swapping infeasible: %+v", r)
	}
}

func TestChargingAndCarriedReplan(t *testing.T) {
	start, charger, drop := cell{X: 0}, cell{X: 1}, cell{X: 3}
	s := base(4, 1, 12)
	s.Chargers = []cell{charger}
	s.Robots = []aislecourse.Robot{{ID: "A", Start: start, Battery: 1, Capacity: 3}}
	s.Tasks = []aislecourse.Task{{ID: "task", Pickup: start, Drop: drop, Robot: "A"}}
	s.Blocks = []aislecourse.Block{{Cell: cell{X: 2}, From: 3, Until: 5}}
	r := run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Solved || r.Metrics.ChargeTicks < 2 || r.Metrics.Makespan < 6 {
		t.Fatalf("expected time-dependent charging and blocked-cell wait: %+v", r)
	}
	if first := r.Routes[0].Steps[1]; first.Cell != charger || first.Battery != 0 || first.Progress != 1 {
		t.Fatalf("expected carried payload with drained battery on arrival at charger: %+v", first)
	}
	s.Horizon--
	s.Robots[0].Start, s.Robots[0].Battery = charger, 0
	s.Tasks[0].Pickup, s.Tasks[0].Carried = charger, true
	s.Blocks[0].From--
	s.Blocks[0].Until--
	replanned := run(t, s, aislecourse.Options{})
	if replanned.Status != aislecourse.Solved || replanned.Routes[0].Steps[0].Progress != 1 {
		t.Fatalf("replan dropped the carried load: %+v", replanned)
	}
	// Verify refuses both a forged battery trace and a head-on swap.
	replanned.Routes[0].Steps[1].Battery = 0
	if err := aislecourse.Verify(s, replanned); err == nil {
		t.Fatal("verifier accepted inconsistent wait charging")
	}
}

func TestMustMoveBeforeFutureClosure(t *testing.T) {
	s := base(2, 1, 8)
	s.Robots = []aislecourse.Robot{{ID: "idle", Start: cell{}, Battery: 1, Capacity: 1}}
	s.Blocks = []aislecourse.Block{{Cell: cell{}, From: 4, Until: 5}}
	r := run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Solved || r.Metrics.Makespan != 1 || r.Routes[0].Steps[1].Cell != (cell{X: 1}) {
		t.Fatalf("idle robot must move to a safe parking cell: %+v", r)
	}
	s.Robots[0].Battery = 0
	r = run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.HorizonExhausted {
		t.Fatalf("immobile robot has no horizon-safe placement: %+v", r)
	}
	s.Blocks[0].From = 0
	r = run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Infeasible {
		t.Fatalf("blocked initial state did not prove infeasibility: %+v", r)
	}
}

func TestAssignmentIsDistinctFromProofAndBudget(t *testing.T) {
	s := base(4, 1, 10)
	s.Robots = []aislecourse.Robot{{ID: "A", Start: cell{}, Battery: 3, Capacity: 3}}
	s.Tasks = []aislecourse.Task{
		{ID: "far", Pickup: cell{X: 2}, Drop: cell{X: 3}},
		{ID: "near", Pickup: cell{}, Drop: cell{X: 1}},
	}
	r := run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.AssignmentFailed || r.Assignment != "heuristic" {
		t.Fatalf("greedy dead end should stay distinct from infeasibility: %+v", r)
	}
	s.Tasks[0].Robot, s.Tasks[1].Robot = "A", "A"
	r = run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Infeasible || r.Assignment != "fixed" {
		t.Fatalf("unexpected fixed-order proof status: %+v", r)
	}
	s.Tasks[0], s.Tasks[1] = s.Tasks[1], s.Tasks[0]
	r = run(t, s, aislecourse.Options{})
	if r.Status != aislecourse.Solved {
		t.Fatalf("reordered path should be viable: %+v", r)
	}
	r = run(t, s, aislecourse.Options{MaxLowStates: 1})
	if r.Status != aislecourse.BudgetExhausted {
		t.Fatalf("tiny state limit reported an unproved answer: %+v", r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := aislecourse.Plan(ctx, s, aislecourse.Options{})
	if err != nil || r.Status != aislecourse.Canceled {
		t.Fatalf("canceled planner returned %+v, %v", r, err)
	}
	ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	r, err = aislecourse.Plan(ctx, s, aislecourse.Options{})
	if err != nil || r.Status != aislecourse.BudgetExhausted {
		t.Fatalf("timed-out planner returned %+v, %v", r, err)
	}
}

func TestVerifierRejectsCrossingEdges(t *testing.T) {
	s := base(2, 1, 1)
	s.Robots = []aislecourse.Robot{
		{ID: "A", Start: cell{}, Battery: 1, Capacity: 1},
		{ID: "B", Start: cell{X: 1}, Battery: 1, Capacity: 1},
	}
	r := aislecourse.Result{
		Version: 1, Status: aislecourse.Solved, Metrics: aislecourse.Metrics{Makespan: 1, TotalMoves: 2},
		Routes: []aislecourse.Route{
			{Robot: "A", Steps: []aislecourse.Step{{Cell: cell{}, Battery: 1}, {Cell: cell{X: 1}}}},
			{Robot: "B", Steps: []aislecourse.Step{{Cell: cell{X: 1}, Battery: 1}, {Cell: cell{}}}},
		},
	}
	if err := aislecourse.Verify(s, r); err == nil || !strings.Contains(err.Error(), "swap") {
		t.Fatalf("expected edge swap rejection, got %v", err)
	}
}

func TestDecoderRejectsAmbiguousAndOverlongJSON(t *testing.T) {
	for _, input := range []string{
		`{"version":1,"version":1}`, `{"version":1,"Width":4}`, `[]`, `{}{}`,
		`{"version":1,"width":2,"height":1,"horizon":2,
		"robots":[{"id":"a","start":{"x":0,"y":0},"battery":1,"capacity":1}],
		"walls":[],"wall\u017f":[]}`,
		strings.Repeat("[", 100) + "0" + strings.Repeat("]", 100),
		strings.Repeat(" ", aislecourse.MaxScenarioBytes+1),
	} {
		if _, err := aislecourse.Decode(strings.NewReader(input)); err == nil {
			t.Fatalf("accepted invalid input of length %d", len(input))
		}
	}
}

// referenceJoint enumerates synchronized joint actions for exactly two
// single-task robots. It does not use A*, summaries, constraints, dominance,
// reservation lookup, or the planner's private representation.
func referenceJoint(s aislecourse.Scenario) bool {
	type agent struct {
		where    cell
		energy   int
		progress int
	}
	type joint struct{ a, b agent }
	passable := func(c cell, tick int) bool {
		if c.X < 0 || c.X >= s.Width || c.Y < 0 || c.Y >= s.Height {
			return false
		}
		for _, wall := range s.Walls {
			if c == wall {
				return false
			}
		}
		for _, block := range s.Blocks {
			if c == block.Cell && tick >= block.From && tick < block.Until {
				return false
			}
		}
		return true
	}
	pickDeliver := func(a agent, task aislecourse.Task) agent {
		if a.progress == 0 && a.where == task.Pickup {
			a.progress = 1
		}
		if a.progress == 1 && a.where == task.Drop {
			a.progress = 2
		}
		return a
	}
	choices := func(a agent, robot int, tick int) []agent {
		var result []agent
		for _, delta := range []cell{{}, {X: -1}, {X: 1}, {Y: -1}, {Y: 1}} {
			c := cell{X: a.where.X + delta.X, Y: a.where.Y + delta.Y}
			if !passable(c, tick) {
				continue
			}
			n := a
			n.where = c
			if c == a.where {
				for _, charger := range s.Chargers {
					if c == charger && n.energy < s.Robots[robot].Capacity {
						n.energy++
					}
				}
			} else {
				if n.energy == 0 {
					continue
				}
				n.energy--
			}
			result = append(result, pickDeliver(n, s.Tasks[robot]))
		}
		return result
	}
	a, b := s.Robots[0], s.Robots[1]
	if !passable(a.Start, 0) || !passable(b.Start, 0) {
		return false
	}
	first := joint{
		pickDeliver(agent{where: a.Start, energy: a.Battery}, s.Tasks[0]),
		pickDeliver(agent{where: b.Start, energy: b.Battery}, s.Tasks[1]),
	}
	current := map[joint]bool{first: true}
	for tick := 1; tick <= s.Horizon && len(current) > 0; tick++ {
		next := make(map[joint]bool)
		for existing := range current {
			for _, x := range choices(existing.a, 0, tick) {
				for _, y := range choices(existing.b, 1, tick) {
					if x.where == y.where || (x.where == existing.b.where && y.where == existing.a.where) {
						continue
					}
					next[joint{x, y}] = true
				}
			}
		}
		current = next
	}
	for final := range current {
		if final.a.progress == 2 && final.b.progress == 2 {
			return true
		}
	}
	return false
}

func TestFixedBoundedSearchAgainstJointOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(1129))
	var feasible, impossible int
	for i := 0; i < 144; i++ {
		s := base(3, 2, 3+rng.Intn(4))
		cells := []cell{{}, {X: 1}, {X: 2}, {Y: 1}, {X: 1, Y: 1}, {X: 2, Y: 1}}
		rng.Shuffle(len(cells), func(i, j int) { cells[i], cells[j] = cells[j], cells[i] })
		if rng.Intn(2) == 0 {
			s.Walls = []cell{cells[len(cells)-1]}
			cells = cells[:len(cells)-1]
		}
		if rng.Intn(3) != 0 {
			s.Chargers = []cell{cells[rng.Intn(len(cells))]}
		}
		if rng.Intn(2) == 0 {
			start := 1 + rng.Intn(s.Horizon)
			s.Blocks = []aislecourse.Block{{Cell: cells[rng.Intn(len(cells))], From: start, Until: start + 1}}
		}
		for j, id := range []string{"A", "B"} {
			s.Robots = append(s.Robots, aislecourse.Robot{ID: id, Start: cells[j], Capacity: 4, Battery: rng.Intn(5)})
			s.Tasks = append(s.Tasks, aislecourse.Task{ID: id + "-job",
				Pickup: cells[rng.Intn(len(cells))], Drop: cells[rng.Intn(len(cells))], Robot: id})
		}
		expected := referenceJoint(s)
		r := run(t, s, aislecourse.Options{})
		if r.Status == aislecourse.BudgetExhausted || (r.Status == aislecourse.Solved) != expected {
			t.Fatalf("scenario %d expected feasible=%v, got %+v with input %+v", i, expected, r, s)
		}
		if expected {
			feasible++
		} else {
			impossible++
		}
	}
	if feasible == 0 || impossible == 0 {
		t.Fatal("oracle suite did not exercise both expected results")
	}
	t.Logf("joint-state oracle matched %d feasible and %d infeasible bounded cases", feasible, impossible)
}

func BenchmarkPassingBay(b *testing.B) {
	s := base(3, 2, 9)
	s.Walls = []cell{{Y: 1}, {X: 2, Y: 1}}
	s.Robots = []aislecourse.Robot{
		{ID: "A", Start: cell{}, Battery: 8, Capacity: 8}, {ID: "B", Start: cell{X: 2}, Battery: 8, Capacity: 8},
	}
	s.Tasks = []aislecourse.Task{
		{ID: "A-job", Pickup: cell{}, Drop: cell{X: 2}, Robot: "A"},
		{ID: "B-job", Pickup: cell{X: 2}, Drop: cell{}, Robot: "B"},
	}
	for b.Loop() {
		r, err := aislecourse.Plan(context.Background(), s, aislecourse.Options{})
		if err != nil || r.Status != aislecourse.Solved {
			b.Fatalf("unexpected benchmark plan: %+v, %v", r, err)
		}
	}
}
