package aislecourse

import (
	"fmt"
	"slices"
	"sort"
)

func (p *search) assign() ([][]int, Status, string, error) {
	s := p.world.scenario
	assignment := make([][]int, len(s.Robots))
	index := make(map[string]int, len(s.Robots))
	for i, robot := range s.Robots {
		index[robot.ID] = i
	}
	for i, task := range s.Tasks {
		if task.Carried {
			robot := index[task.Robot]
			assignment[robot] = append(assignment[robot], i)
		}
	}
	for i, task := range s.Tasks {
		if !task.Carried && task.Robot != "" {
			robot := index[task.Robot]
			assignment[robot] = append(assignment[robot], i)
		}
	}
	cost := make([]int, len(s.Robots))
	for i, tasks := range assignment {
		points := p.world.prefix(tasks)
		cost[i] = p.estimate(p.world.index(s.Robots[i].Start), points)
		feasible, err := p.staticFeasible(s.Robots[i], points)
		if err != nil {
			return nil, "", "", err
		}
		if !feasible {
			return nil, Infeasible,
				fmt.Sprintf("robot %s cannot reach its ordered fixed waypoints even without moving obstacles or other robots", s.Robots[i].ID), nil
		}
	}
	type candidate struct {
		robot, total, added int
	}
	for i, task := range s.Tasks {
		if task.Robot != "" {
			continue
		}
		var choices []candidate
		for j, tasks := range assignment {
			points := p.world.prefix(append(slices.Clone(tasks), i))
			d := p.estimate(p.world.index(s.Robots[j].Start), points)
			if d >= 0 {
				choices = append(choices, candidate{j, d, d - cost[j]})
			}
		}
		sort.Slice(choices, func(a, b int) bool {
			x, y := choices[a], choices[b]
			if x.total != y.total {
				return x.total < y.total
			}
			if x.added != y.added {
				return x.added < y.added
			}
			return s.Robots[x.robot].ID < s.Robots[y.robot].ID
		})
		placed := false
		for _, option := range choices {
			j := option.robot
			tasks := append(slices.Clone(assignment[j]), i)
			feasible, err := p.staticFeasible(s.Robots[j], p.world.prefix(tasks))
			if err != nil {
				return nil, "", "", err
			}
			if feasible {
				assignment[j], cost[j], placed = tasks, option.total, true
				break
			}
		}
		if !placed {
			return nil, AssignmentFailed, fmt.Sprintf("no statically feasible greedy append for task %s; other task orders may work", task.ID), nil
		}
	}
	return assignment, "", "", nil
}

func (p *search) estimate(start int, points []int) int {
	length := 0
	for _, goal := range points {
		distance := p.world.distance(goal)[start]
		if distance < 0 {
			return -1
		}
		length += distance
		start = goal
	}
	return length
}

type staticState struct {
	cell, progress, battery int
}

func (p *search) staticFeasible(robot Robot, points []int) (bool, error) {
	w := p.world
	start := w.index(robot.Start)
	first := advance(points, 0, start)
	if first == len(points) {
		return true, nil
	}
	if p.estimate(start, points) < 0 {
		return false, nil
	}
	if err := p.retain(); err != nil {
		return false, err
	}
	initial := staticState{start, first, robot.Battery}
	queue := []staticState{initial}
	best := map[[2]int]int{{start, first}: robot.Battery}
	enqueue := func(next staticState) error {
		key := [2]int{next.cell, next.progress}
		if prev, exists := best[key]; exists && prev >= next.battery {
			return nil
		}
		if err := p.retain(); err != nil {
			return err
		}
		best[key] = next.battery
		queue = append(queue, next)
		return nil
	}
	for cursor := 0; cursor < len(queue); cursor++ {
		if err := p.ctx.Err(); err != nil {
			return false, err
		}
		cur := queue[cursor]
		if cur.battery < best[[2]int{cur.cell, cur.progress}] {
			continue
		}
		p.result.Metrics.LowLevelExpanded++
		if cur.progress == len(points) {
			return true, nil
		}
		if w.charger[cur.cell] && cur.battery < robot.Capacity {
			// With no clock or other robots, filling a battery at this
			// charger dominates leaving it with a partial charge.
			if err := enqueue(staticState{cur.cell, cur.progress, robot.Capacity}); err != nil {
				return false, err
			}
			continue
		}
		if cur.battery == 0 {
			continue
		}
		for _, next := range w.next[cur.cell] {
			if err := enqueue(staticState{next, advance(points, cur.progress, next), cur.battery - 1}); err != nil {
				return false, err
			}
		}
	}
	return false, nil
}
