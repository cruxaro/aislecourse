package aislecourse

import (
	"container/heap"
	"encoding/binary"
	"fmt"
	"slices"
	"sort"
)

type constraint struct {
	robot int
	reservation
}

type conflict struct {
	a, b constraint
}

type conflictNode struct {
	constraints []constraint
	paths       [][]searchState
	cost        int
	makespan    int
	serial      int
}

func (n *conflictNode) score() {
	for _, path := range n.paths {
		n.cost += len(path) - 1
		n.makespan = max(n.makespan, len(path)-1)
	}
}

type conflictQueue []*conflictNode

func (q conflictQueue) Len() int      { return len(q) }
func (q conflictQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q conflictQueue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.cost != b.cost {
		return a.cost < b.cost
	}
	if a.makespan != b.makespan {
		return a.makespan < b.makespan
	}
	return a.serial < b.serial
}
func (q *conflictQueue) Push(item any) { *q = append(*q, item.(*conflictNode)) }
func (q *conflictQueue) Pop() any {
	tail := len(*q) - 1
	item := (*q)[tail]
	(*q)[tail] = nil
	*q = (*q)[:tail]
	return item
}

func constraintKey(list []constraint) string {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.robot != b.robot {
			return a.robot < b.robot
		}
		if a.tick != b.tick {
			return a.tick < b.tick
		}
		if a.from != b.from {
			return a.from < b.from
		}
		return a.to < b.to
	})
	key := make([]byte, 0, 7*len(list))
	for _, c := range list {
		key = append(key, byte(c.robot))
		key = binary.LittleEndian.AppendUint16(key, uint16(c.tick))
		key = binary.LittleEndian.AppendUint16(key, uint16(c.from+1))
		key = binary.LittleEndian.AppendUint16(key, uint16(c.to))
	}
	return string(key)
}

func occupied(path []searchState, tick int) int {
	return path[min(tick, len(path)-1)].cell
}

func firstConflict(paths [][]searchState, makespan int) (conflict, bool) {
	for tick := 0; tick <= makespan; tick++ {
		for i, left := range paths {
			for j := i + 1; j < len(paths); j++ {
				right := paths[j]
				a, b := occupied(left, tick), occupied(right, tick)
				if a == b {
					r := reservation{tick, -1, a}
					return conflict{constraint{i, r}, constraint{j, r}}, true
				}
				if tick > 0 && a == occupied(right, tick-1) && b == occupied(left, tick-1) {
					return conflict{
						constraint{i, reservation{tick, b, a}},
						constraint{j, reservation{tick, a, b}},
					}, true
				}
			}
		}
	}
	return conflict{}, false
}

func (p *search) solve(assignments [][]int) ([][]searchState, error) {
	root := &conflictNode{paths: make([][]searchState, len(assignments))}
	for i, tasks := range assignments {
		route, err := p.route(i, tasks, nil)
		if err != nil || route == nil {
			return nil, err
		}
		root.paths[i] = route
	}
	root.score()
	queue := conflictQueue{root}
	seen := map[string]bool{"": true}
	serial := 0
	for len(queue) > 0 {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		if p.result.Metrics.CBSExpanded == p.options.MaxCBSNodes {
			return nil, fmt.Errorf("CBS node limit: %w", errBudget)
		}
		node := heap.Pop(&queue).(*conflictNode)
		p.result.Metrics.CBSExpanded++
		collision, found := firstConflict(node.paths, node.makespan)
		if !found {
			return node.paths, nil
		}
		p.result.Metrics.Conflicts++
		if len(node.constraints) == maxConstraints {
			return nil, fmt.Errorf("per-branch constraint limit: %w", errBudget)
		}
		for _, rule := range []constraint{collision.a, collision.b} {
			rules := append(slices.Clone(node.constraints), rule)
			key := constraintKey(rules)
			if seen[key] {
				continue
			}
			seen[key] = true
			route, err := p.route(rule.robot, assignments[rule.robot], rules)
			if err != nil {
				return nil, err
			}
			if route == nil {
				continue
			}
			serial++
			child := &conflictNode{constraints: rules, paths: slices.Clone(node.paths), serial: serial}
			child.paths[rule.robot] = route
			child.score()
			heap.Push(&queue, child)
		}
	}
	return nil, nil
}
