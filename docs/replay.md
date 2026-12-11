# Scenario and result format

The CLI and HTTP API consume the same version 1 JSON object. Read `cmd/aislecourse/warehouse.json` for a valid sample. Coordinates are zero-based with `x` for columns and `y` for rows.

| Field | Meaning |
| --- | --- |
| `version` | Use 1. |
| `width`, `height` | 1–32 cells in each direction. |
| `horizon` | 1–256 planning ticks. Tick 0 is the initial placement. |
| `walls` | Unique impassable coordinates, with no more entries than the grid has cells. |
| `chargers` | Unique passable coordinates where a wait adds one charge unit. |
| `blocks` | Up to 512 records with `cell`, `from`, and `until`. Each interval is active from its start and stops before its end, which may be `horizon + 1`. |
| `robots` | 1–8 entries with `id`, `start`, `battery`, and `capacity`. Starts must be distinct, and capacity is 1–96. |
| `tasks` | Up to 32 entries with `id`, `pickup`, `drop`, and optional `robot` and `carried`. |

IDs contain 1–48 ASCII letters, digits, periods, underscores or hyphens. Within each entity type, IDs are unique. A task marked `carried: true` needs a valid robot binding and a pickup equal to that robot's supplied start cell. Each robot can already carry one task. The planner counts that pickup at tick 0 if it has yet to reach the drop. Consecutive waypoints at the current cell are completed on the same tick.

Unbound tasks are assigned in input order. Existing carried tasks take precedence, then previously bound tasks in input order, then the greedy additions. Replanning in the workbench snapshots current charge and positions, removes completed tasks, and advances or trims the remaining closure intervals. It binds carried jobs to the current robot so a replan cannot transfer the load.

Each successful result contains a `routes` array with robot IDs, their ordered task IDs, optional charging intervals, and one step per displayed tick. Each step contains a `cell`, `battery`, and `progress`. Progress is the count of completed pickup or drop waypoints. Odd progress means the robot carries its current job. The reported makespan includes any parking moves. Completed routes still hold their last placement for the unused part of the requested horizon. Charging intervals report the arrival ticks of waits that actually raise charge, with a half-open `from` and `until`.

| Status | Interpretation |
| --- | --- |
| `solved` | The combined route set passed verification. |
| `infeasible` | A blocked initial placement or static reachability test disproved the specified starting state or fixed task sequence. |
| `assignment_failed` | The greedy method could not append an unbound task. Another task order or assignment may work. |
| `horizon_exhausted` | Exhaustive search found no plan for the selected assignment and order within this horizon. |
| `budget_exhausted` | A state, constraint, CBS node, or wall-clock bound stopped exploration before a proof. |
| `canceled` | Planning was interrupted. |

The CLI exits 0 for solved, 1 for infeasibility, assignment failure or horizon exhaustion, 2 for input and command errors, and 3 for budget exhaustion or cancellation. `aislecourse plan` defaults to 150,000 retained low-level states, 1,200 expanded CBS nodes, and three seconds. Any one CBS branch may hold at most 160 constraints.

The server binds only to an explicitly selected loopback address. GET `/api/scenario` returns the sample. POST `/api/plan` accepts `application/json` with at most 96 KiB. It returns result JSON or an error object. Read and write deadlines and one active solver keep the editor responsive. No scenario is saved or sent elsewhere.
