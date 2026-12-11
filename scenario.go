// Package aislecourse plans discrete, battery-constrained warehouse routes.
package aislecourse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	MaxScenarioBytes = 96 << 10
	MaxSize          = 32
	MaxHorizon       = 256
	MaxRobots        = 8
	MaxTasks         = 32
	MaxCapacity      = 96
	MaxBlocks        = 512
)

type Cell struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type Block struct {
	Cell  Cell `json:"cell"`
	From  int  `json:"from"`
	Until int  `json:"until"`
}

type Robot struct {
	ID       string `json:"id"`
	Start    Cell   `json:"start"`
	Battery  int    `json:"battery"`
	Capacity int    `json:"capacity"`
}

type Task struct {
	ID      string `json:"id"`
	Pickup  Cell   `json:"pickup"`
	Drop    Cell   `json:"drop"`
	Robot   string `json:"robot,omitempty"`
	Carried bool   `json:"carried,omitempty"`
}

// Scenario sets a finite time horizon. A block is active at its From tick and
// inactive at its Until tick. A carried task must start on its bound robot.
type Scenario struct {
	Version  int     `json:"version"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Horizon  int     `json:"horizon"`
	Walls    []Cell  `json:"walls"`
	Chargers []Cell  `json:"chargers"`
	Blocks   []Block `json:"blocks"`
	Robots   []Robot `json:"robots"`
	Tasks    []Task  `json:"tasks"`
}

// Decode reads at most MaxScenarioBytes, checks a single JSON object and
// validates all scenario fields. It consumes the supplied reader to EOF.
func Decode(r io.Reader) (Scenario, error) {
	var s Scenario
	body, err := io.ReadAll(io.LimitReader(r, MaxScenarioBytes+1))
	if err != nil {
		return s, err
	}
	if len(body) > MaxScenarioBytes || !utf8.Valid(body) {
		return s, errors.New("scenario must be UTF-8 JSON of at most 96 KiB")
	}
	tokens := json.NewDecoder(bytes.NewReader(body))
	tokens.UseNumber()
	if err := checkJSON(tokens, 0); err != nil {
		return s, err
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, err
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return s, errors.New("expected one warehouse scenario")
	}
	return s, s.Validate()
}

func checkJSON(d *json.Decoder, depth int) error {
	if depth > 8 {
		return errors.New("scenario JSON exceeds the nesting limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || name == "" || strings.IndexFunc(name, func(c rune) bool {
				return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_')
			}) >= 0 || keys[name] {
				return fmt.Errorf("invalid or repeated scenario member %q", key)
			}
			keys[name] = true
			if err := checkJSON(d, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := checkJSON(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

func (s Scenario) inside(p Cell) bool {
	return p.X >= 0 && p.Y >= 0 && p.X < s.Width && p.Y < s.Height
}

// Validate checks the structural input limits without running a solver.
func (s Scenario) Validate() error {
	if s.Version != 1 || s.Width < 1 || s.Height < 1 || s.Width > MaxSize || s.Height > MaxSize ||
		s.Horizon < 1 || s.Horizon > MaxHorizon {
		return errors.New("expected version 1, dimensions 1..32, and horizon 1..256")
	}
	cellCount := s.Width * s.Height
	if len(s.Walls) > cellCount || len(s.Chargers) > cellCount || len(s.Blocks) > MaxBlocks ||
		len(s.Robots) < 1 || len(s.Robots) > MaxRobots || len(s.Tasks) > MaxTasks {
		return errors.New("expected 1..8 robots, at most 32 tasks and 512 temporary blocks, and bounded layout arrays")
	}
	walls := make(map[Cell]bool, len(s.Walls))
	for _, cell := range s.Walls {
		if !s.inside(cell) || walls[cell] {
			return fmt.Errorf("wall %v is outside the layout or repeated", cell)
		}
		walls[cell] = true
	}
	passable := func(cell Cell) bool {
		return s.inside(cell) && !walls[cell]
	}
	chargers := make(map[Cell]bool, len(s.Chargers))
	for _, p := range s.Chargers {
		if !passable(p) || chargers[p] {
			return fmt.Errorf("charger %v must be unique and on a passable cell", p)
		}
		chargers[p] = true
	}
	for _, block := range s.Blocks {
		if !s.inside(block.Cell) || block.From < 0 || block.Until <= block.From || block.Until > s.Horizon+1 {
			return fmt.Errorf("block at %v needs a valid half-open interval within the horizon", block.Cell)
		}
	}
	robots := make(map[string]Robot, len(s.Robots))
	starts := make(map[Cell]bool, len(s.Robots))
	for _, r := range s.Robots {
		if !validID(r.ID) {
			return errors.New("robot IDs must contain 1..48 ASCII letters, digits, dots, underscores or hyphens")
		}
		if _, ok := robots[r.ID]; ok {
			return fmt.Errorf("duplicate robot ID %q", r.ID)
		}
		if !passable(r.Start) || starts[r.Start] || r.Capacity < 1 || r.Capacity > MaxCapacity ||
			r.Battery < 0 || r.Battery > r.Capacity {
			return fmt.Errorf("robot %q needs a unique passable start and a battery within capacity 1..96", r.ID)
		}
		starts[r.Start] = true
		robots[r.ID] = r
	}
	tasks := make(map[string]bool, len(s.Tasks))
	carried := make(map[string]bool)
	for _, t := range s.Tasks {
		if !validID(t.ID) {
			return errors.New("task IDs must contain 1..48 ASCII letters, digits, dots, underscores or hyphens")
		}
		if tasks[t.ID] || !passable(t.Pickup) || !passable(t.Drop) {
			return fmt.Errorf("task %q needs a unique ID and passable pickup and drop cells", t.ID)
		}
		tasks[t.ID] = true
		r, hasRobot := robots[t.Robot]
		if t.Robot != "" && !hasRobot {
			return fmt.Errorf("task %q names an unknown robot", t.ID)
		}
		if t.Carried {
			if !hasRobot || t.Pickup != r.Start || carried[t.Robot] {
				return fmt.Errorf("carried task %q must be the only carried task for its robot and start at that robot's cell", t.ID)
			}
			carried[t.Robot] = true
		}
	}
	return nil
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 48 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
