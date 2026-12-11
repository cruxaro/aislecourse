package aislecourse

type world struct {
	scenario  Scenario
	size      int
	wall      []bool
	charger   []bool
	blocked   []bool
	lastBlock []int
	next      [][]int
	dist      map[int][]int
}

func newWorld(s Scenario) *world {
	n := s.Width * s.Height
	w := &world{
		scenario: s, size: n, wall: make([]bool, n), charger: make([]bool, n),
		blocked: make([]bool, n*(s.Horizon+1)), lastBlock: make([]int, n),
		next: make([][]int, n), dist: make(map[int][]int),
	}
	for i := range w.lastBlock {
		w.lastBlock[i] = -1
	}
	for _, p := range s.Walls {
		w.wall[w.index(p)] = true
	}
	for _, p := range s.Chargers {
		w.charger[w.index(p)] = true
	}
	for _, b := range s.Blocks {
		cell := w.index(b.Cell)
		w.lastBlock[cell] = max(w.lastBlock[cell], b.Until-1)
		for tick := b.From; tick < b.Until; tick++ {
			w.blocked[tick*n+cell] = true
		}
	}
	for cell := range n {
		if w.wall[cell] {
			continue
		}
		p := w.cell(cell)
		for _, q := range []Cell{{p.X, p.Y - 1}, {p.X - 1, p.Y}, {p.X + 1, p.Y}, {p.X, p.Y + 1}} {
			if s.inside(q) && !w.wall[w.index(q)] {
				w.next[cell] = append(w.next[cell], w.index(q))
			}
		}
	}
	return w
}

func (w *world) index(p Cell) int { return p.Y*w.scenario.Width + p.X }
func (w *world) cell(i int) Cell  { return Cell{i % w.scenario.Width, i / w.scenario.Width} }

func (w *world) isBlocked(cell, tick int) bool {
	return w.blocked[tick*w.size+cell]
}

func (w *world) distance(goal int) []int {
	if d := w.dist[goal]; d != nil {
		return d
	}
	d := make([]int, w.size)
	for i := range d {
		d[i] = -1
	}
	d[goal] = 0
	queue := []int{goal}
	for cursor := 0; cursor < len(queue); cursor++ {
		cell := queue[cursor]
		for _, next := range w.next[cell] {
			if d[next] == -1 {
				d[next] = d[cell] + 1
				queue = append(queue, next)
			}
		}
	}
	w.dist[goal] = d
	return d
}

func (w *world) prefix(tasks []int) []int {
	result := make([]int, 0, 2*len(tasks))
	for _, task := range tasks {
		job := w.scenario.Tasks[task]
		result = append(result, w.index(job.Pickup), w.index(job.Drop))
	}
	return result
}

func advance(points []int, progress, cell int) int {
	for progress < len(points) && points[progress] == cell {
		progress++
	}
	return progress
}

func (w *world) nextBattery(from, to, battery, capacity int) (int, bool) {
	if from == to {
		if w.charger[to] {
			return min(battery+1, capacity), true
		}
		return battery, true
	}
	return battery - 1, battery > 0
}
