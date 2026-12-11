package aislecourse

import (
	"container/heap"
	"slices"
)

type searchState struct {
	tick     int
	cell     int
	battery  int
	progress int
}

type searchNode struct {
	state  searchState
	parent int
}

type openItem struct {
	id int
	f  int
	t  int
}

type openQueue []openItem

func (q openQueue) Len() int      { return len(q) }
func (q openQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q openQueue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.f != b.f {
		return a.f < b.f
	}
	if a.t != b.t {
		return a.t > b.t
	}
	return a.id < b.id
}
func (q *openQueue) Push(item any) { *q = append(*q, item.(openItem)) }
func (q *openQueue) Pop() any {
	tail := len(*q) - 1
	item := (*q)[tail]
	*q = (*q)[:tail]
	return item
}

type reservation struct {
	tick, from, to int // from -1 means vertex reservation
}

type bounds struct {
	forbidden map[reservation]bool
	lastBlock []int
}

func (w *world) restrictions(forRobot int, constraints []constraint) bounds {
	b := bounds{forbidden: make(map[reservation]bool), lastBlock: slices.Clone(w.lastBlock)}
	for _, c := range constraints {
		if c.robot != forRobot {
			continue
		}
		b.forbidden[c.reservation] = true
		if c.from == -1 {
			b.lastBlock[c.to] = max(b.lastBlock[c.to], c.tick)
		}
	}
	return b
}

func (w *world) permitted(b bounds, from, to, tick int) bool {
	return !w.isBlocked(to, tick) &&
		!b.forbidden[reservation{tick, -1, to}] &&
		!b.forbidden[reservation{tick, from, to}]
}

func (p *search) route(index int, tasks []int, constraints []constraint) ([]searchState, error) {
	w, horizon := p.world, p.world.scenario.Horizon
	robot := w.scenario.Robots[index]
	start := w.index(robot.Start)
	points := w.prefix(tasks)
	b := w.restrictions(index, constraints)
	if !w.permitted(b, -1, start, 0) {
		return nil, nil
	}
	dist := make([][]int, len(points))
	remainder := make([]int, len(points))
	for i := len(points) - 1; i >= 0; i-- {
		dist[i] = w.distance(points[i])
		if i+1 < len(points) {
			link := dist[i+1][points[i]]
			if link < 0 {
				return nil, nil
			}
			remainder[i] = remainder[i+1] + link
		}
	}
	heuristic := func(s searchState) int {
		if s.progress == len(points) {
			return 0
		}
		step := dist[s.progress][s.cell]
		if step < 0 {
			return horizon + 1
		}
		return step + remainder[s.progress]
	}

	// At an equal time and waypoint phase, a higher-battery visit can perform
	// every continuation of a lower-battery visit. Arrival time remains part
	// of identity because reservations and obstacles are time-dependent.
	scale := len(points) + 1
	key := func(s searchState) int {
		return (s.tick*w.size+s.cell)*scale + s.progress
	}
	best := make(map[int]int)
	var nodes []searchNode
	var queue openQueue
	enqueue := func(s searchState, parent int) error {
		f := s.tick + heuristic(s)
		if f > horizon {
			return nil
		}
		k := key(s)
		if i, found := best[k]; found && nodes[i].state.battery >= s.battery {
			return nil
		}
		if err := p.retain(); err != nil {
			return err
		}
		id := len(nodes)
		nodes = append(nodes, searchNode{s, parent})
		best[k] = id
		heap.Push(&queue, openItem{id, f, s.tick})
		return nil
	}
	initial := searchState{0, start, robot.Battery, advance(points, 0, start)}
	if err := enqueue(initial, -1); err != nil {
		return nil, err
	}
	for len(queue) > 0 {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		item := heap.Pop(&queue).(openItem)
		current := nodes[item.id].state
		if best[key(current)] != item.id {
			continue
		}
		p.result.Metrics.LowLevelExpanded++
		if current.progress == len(points) && current.tick > b.lastBlock[current.cell] {
			path := make([]searchState, current.tick+1)
			for i := item.id; i >= 0; i = nodes[i].parent {
				s := nodes[i].state
				path[s.tick] = s
			}
			return path, nil
		}
		if current.tick == horizon {
			continue
		}
		for _, next := range w.next[current.cell] {
			if current.battery == 0 {
				break
			}
			if !w.permitted(b, current.cell, next, current.tick+1) {
				continue
			}
			s := searchState{current.tick + 1, next, current.battery - 1, advance(points, current.progress, next)}
			if err := enqueue(s, item.id); err != nil {
				return nil, err
			}
		}
		if w.permitted(b, current.cell, current.cell, current.tick+1) {
			battery, _ := w.nextBattery(current.cell, current.cell, current.battery, robot.Capacity)
			s := searchState{current.tick + 1, current.cell, battery, current.progress}
			if err := enqueue(s, item.id); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}
