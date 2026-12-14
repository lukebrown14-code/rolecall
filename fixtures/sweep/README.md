# Sweep parity fixtures

Recorded board responses and a Workspace the Go Sweep reads: `run_sweep`
(`internal/mcp/tests/sweep_tools_test.go`). `report.md` is the report the Sweep writes from
them, and the test compares the run against it. Every company, person and posting is
fictional, and no test calls a real board.

`responses.json` maps each URL a Sweep fetches to a `status` and a body: `json` for an API
response, `text` for a page.
