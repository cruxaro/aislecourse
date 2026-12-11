# Technical interview notes

Aislecourse plans a batch of warehouse deliveries and shows how timing and battery levels interact. A robot holds one discrete cell each tick, and its state keeps battery and position separately from pickup and drop progress. A shortest spatial route alone may fail because a temporary closure blocks its arrival tick, a second robot reserves a cell, or the move would drain its remaining charge.

Use an obstacle-aware lower bound through remaining waypoints for time-expanded A*. At the same cell, time and waypoint index, higher battery dominates lower battery. The solver preserves the clock in its state identity because arrivals at earlier and later ticks are not interchangeable. Static reachability drops the clock and other robots. A static failure is stronger than a failure to fit one horizon.

Individual shortest routes can collide. CBS finds the first conflict and branches on forbidding that exact event for either participant. Any conflict-free solution must satisfy at least one branch, so neither branch can be dropped just because its local detour costs more. A state verifier recalculates moves, charge, service, collisions, and parking from the returned routes. A separate small oracle enumerates joint actions without using CBS or A*.

The first proof test used a closed corridor at horizon nine and expected the default budget to find no plan. In practice the complete search crossed 150,000 states before a proof and correctly returned budget exhaustion. One test now explicitly exercises that bound, and a separate bounded-horizon case independently checks the proved no-plan result. The difference matters to an operator deciding whether to wait longer, expand the horizon, or change a layout.

A larger planner would need corridor-oriented conflict reasoning or stronger admissible heuristics to reduce repeated replanning. A real deployment would also need continuous trajectories, clearance, uncertain execution, hardware interlocks, and validation outside this discrete model.
