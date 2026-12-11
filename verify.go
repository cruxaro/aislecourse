package aislecourse

import (
	"errors"
	"fmt"
	"slices"
)

// Verify checks a solved route set directly against the scenario, without
// relying on the search frontier, constraints, or cached battery state.
func Verify(s Scenario, result Result) error {
	if err := s.Validate(); err != nil {
		return err
	}
	if result.Version != 1 || result.Status != Solved || len(result.Routes) != len(s.Robots) {
		return errors.New("expected one solved route for every robot")
	}
	h := result.Metrics.Makespan
	if h < 0 || h > s.Horizon {
		return errors.New("makespan exceeds the declared horizon")
	}
	robots := make(map[string]Robot, len(s.Robots))
	tasks := make(map[string]Task, len(s.Tasks))
	walls, chargers := make(map[Cell]bool), make(map[Cell]bool)
	blocked := make(map[Cell][]Block)
	prefixed := make(map[string][]string)
	for _, p := range s.Walls {
		walls[p] = true
	}
	for _, p := range s.Chargers {
		chargers[p] = true
	}
	for _, block := range s.Blocks {
		blocked[block.Cell] = append(blocked[block.Cell], block)
	}
	for _, r := range s.Robots {
		robots[r.ID] = r
	}
	for _, task := range s.Tasks {
		tasks[task.ID] = task
		if task.Carried {
			prefixed[task.Robot] = append(prefixed[task.Robot], task.ID)
		}
	}
	for _, task := range s.Tasks {
		if task.Robot != "" && !task.Carried {
			prefixed[task.Robot] = append(prefixed[task.Robot], task.ID)
		}
	}

	claimed := make(map[string]bool, len(tasks))
	moves, waits, chargeTicks := 0, 0, 0
	for _, route := range result.Routes {
		r, ok := robots[route.Robot]
		if !ok || len(route.Steps) != h+1 || len(route.Tasks) > len(s.Tasks) {
			return errors.New("route has an invalid robot, duration, or task count")
		}
		delete(robots, route.Robot)
		required := prefixed[route.Robot]
		if len(route.Tasks) < len(required) || !slices.Equal(route.Tasks[:len(required)], required) {
			return fmt.Errorf("robot %s did not preserve its fixed task prefix", route.Robot)
		}
		waypoints := make([]Cell, 0, len(route.Tasks)*2)
		for _, id := range route.Tasks {
			task, exists := tasks[id]
			if !exists || claimed[id] || (task.Robot != "" && task.Robot != route.Robot) {
				return fmt.Errorf("robot %s has a repeated, unknown or mismatched task", route.Robot)
			}
			claimed[id] = true
			waypoints = append(waypoints, task.Pickup, task.Drop)
		}
		prev := r.Start
		battery, progress := r.Battery, 0
		var charged []Charge
		for tick, step := range route.Steps {
			if !s.inside(step.Cell) || walls[step.Cell] {
				return fmt.Errorf("robot %s occupies an invalid cell at tick %d", route.Robot, tick)
			}
			for _, block := range blocked[step.Cell] {
				if block.From <= tick && tick < block.Until {
					return fmt.Errorf("robot %s enters a blocked cell at tick %d", route.Robot, tick)
				}
			}
			if tick == 0 {
				if step.Cell != r.Start {
					return fmt.Errorf("robot %s starts at an incorrect cell", route.Robot)
				}
			} else {
				dx, dy := step.Cell.X-prev.X, step.Cell.Y-prev.Y
				if dx < 0 {
					dx = -dx
				}
				if dy < 0 {
					dy = -dy
				}
				switch dx + dy {
				case 0:
					waits++
					if chargers[step.Cell] && battery < r.Capacity {
						battery++
						chargeTicks++
						if n := len(charged); n > 0 && charged[n-1].Until == tick {
							charged[n-1].Until++
							charged[n-1].Added++
						} else {
							charged = append(charged, Charge{step.Cell, tick, tick + 1, 1})
						}
					}
				case 1:
					battery--
					moves++
				default:
					return fmt.Errorf("robot %s makes a nonadjacent move at tick %d", route.Robot, tick)
				}
			}
			if battery < 0 || battery > r.Capacity || step.Battery != battery {
				return fmt.Errorf("robot %s has an invalid battery transition at tick %d", route.Robot, tick)
			}
			for progress < len(waypoints) && step.Cell == waypoints[progress] {
				progress++
			}
			if step.Progress != progress {
				return fmt.Errorf("robot %s has incorrect task progress at tick %d", route.Robot, tick)
			}
			prev = step.Cell
		}
		if progress != len(waypoints) || !slices.Equal(charged, route.Charges) {
			return fmt.Errorf("robot %s has incomplete tasks or inconsistent charging stops", route.Robot)
		}
		for _, block := range blocked[prev] {
			if block.Until-1 > h {
				return fmt.Errorf("robot %s parks in a future obstruction", route.Robot)
			}
		}
	}
	if len(claimed) != len(tasks) {
		return errors.New("each task must be served exactly once")
	}
	for tick := 0; tick <= h; tick++ {
		occupied := make(map[Cell]string, len(result.Routes))
		type traversal struct{ from, to Cell }
		moved := make(map[traversal]string, len(result.Routes))
		for _, r := range result.Routes {
			to := r.Steps[tick].Cell
			if other := occupied[to]; other != "" {
				return fmt.Errorf("robots %s and %s collide at tick %d", other, r.Robot, tick)
			}
			occupied[to] = r.Robot
			if tick > 0 {
				from := r.Steps[tick-1].Cell
				if other := moved[traversal{to, from}]; other != "" {
					return fmt.Errorf("robots %s and %s swap edges at tick %d", other, r.Robot, tick)
				}
				moved[traversal{from, to}] = r.Robot
			}
		}
	}
	if result.Metrics.TotalMoves != moves || result.Metrics.TotalWaits != waits || result.Metrics.ChargeTicks != chargeTicks {
		return errors.New("reported motion metrics differ from the route steps")
	}
	return nil
}
