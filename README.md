# Aislecourse

Aislecourse is a local workbench for planning warehouse deliveries on a discrete floor grid. Configure robots and chargers, set pickup and drop points, and add timed aisle closures. The planner shows a synchronized route for each robot and runs collision and battery checks before the simulation starts.

![Aislecourse desktop with a warehouse plan and per-robot routes](docs/images/floor-plan.png)

## Install

Use Go 1.25 or newer and a browser. There are no external Go or web dependencies.

Download the [v0.1.0 source archive and SHA-256 manifest](https://github.com/cruxaro/aislecourse/releases/tag/v0.1.0)
with access to the private repository. Verify the archive with
`shasum -a 256 -c SHA256SUMS` before extracting it. Run the commands below
from the extracted directory or a source checkout.

```sh
go install ./cmd/aislecourse
aislecourse serve
```

Open the loopback address printed by the command. The sample already has a fleet, warehouse jobs and a timed closure. Select **Plan routes**, then use the timeline to step through the plan. Change a closure while playback is paused to replan from the current robot positions and charge levels. A carried task stays with the same robot. Use **Export scenario** to save an editable JSON scenario and **Import scenario** to reopen it.

A command-only replay produces the same route format.

```sh
aislecourse plan @sample
aislecourse plan floor.json
```

## What the planner guarantees

Each planned tick has at most one robot in each cell. Robots cannot travel in opposite directions on the same edge or occupy a closed cell. Movement uses battery and a wait on a charger restores it by one unit. Robots keep occupying their final parking cells through the requested horizon. The engine checks that those cells remain available even when the displayed route ends sooner.

A bounded A* search proposes individual routes. Conflict-based search splits vertex and edge conflicts into separate reservations and replans the affected robot in each branch. The engine independently verifies the combined routes. An exhaustive finite search can rule out a plan for a specific assignment, task order, and horizon. The greedy assignment of unbound tasks can fail even when another assignment or task order would work. Search and time budgets produce an explicit incomplete result.

The workbench models discrete cells, uniform motion, and deterministic charging. Its guarantees concern the simulated state and do not establish physical robot safety. [Planning design](docs/design.md). [Scenario and result format](docs/replay.md).

## Verify

```sh
go test ./...
go vet ./...
GOMAXPROCS=1 go test -p=1 -run '^$' -bench BenchmarkPassingBay -benchmem -benchtime 10x -count 5
```

Tests compare the fixed-assignment search with an independent joint-state enumerator on 144 seeded small scenarios. They also check the charging and carried-load replan, a passing bay, future closures, invalid routes, status distinctions and loopback HTTP request boundaries. The bounded benchmark runs one two-robot passing-bay scenario in the Go planner.

[Mobile replanning view](docs/images/replan-narrow.png).
