# Sweep parity fixtures

Recorded board responses and a Workspace that both Sweeps read: `plugin/scripts/sweep.py`
(`plugin/tests/test_sweep_parity.py`) and `run_sweep`
(`internal/mcp/tests/sweep_tools_test.go`). `report.md` is the report `sweep.py` writes from
them; both tests compare against it, so neither can drift alone. Every company, person
and posting is fictional, and no test calls a real board.

`responses.json` maps each URL a Sweep fetches to a `status` and a body: `json` for an API
response, `text` for a page.

To rebuild `report.md` after a deliberate change to the fixtures:

```sh
ROLECALL_UPDATE_SWEEP_REPORT=1 python3 -m pytest plugin/tests/test_sweep_parity.py
```
