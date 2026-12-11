# Execution boundaries

The web server listens on a literal loopback address and checks the request Host and any supplied Origin against that address. It serves bundled files, accepts bounded scenario JSON, and runs at most one active solver. There is no external network call, access to host paths from a scenario, remote robot integration, or persisted server data.

Scenario JSON has a byte and nesting limit and rejects duplicated member names. Typed input validation bounds grid dimensions, tasks, starts, batteries, timers, and physical locations before allocating search state. Planning uses shared state and CBS budgets, a maximum constraint count per branch, and cancellation checks. A timed-out run returns an incomplete status. The verifier rejects bad movement, invalid charge or task state, inaccessible cells, collisions, and unsafe final parking before the server returns a solved result.

Scenario import uses data from an explicitly chosen local file and exposes only those fields in the current browser session. A result is suitable for the specified simulation. Physical operation requires a separate real-world safety and controls system.
