### Benchmark

`zmina benchmark history --since 7d` reads this crew's terminal tasks created within the window and their attributed usage. Compare rows within a stratum only. Matching uses a hash of repository and project, kind, review depth and round, priority class, request length, criteria count and check presence. A stratum needs at least two role/model pairs. The report counts incomplete attribution, mixed roles or models and incomparable tasks separately. Shared usage is unallocated. Totals include closure minutes, done, passed checks, landed changes, verified reviews, verified and forwarded findings, priced dollars and missing prices. Completion is not evidence of quality or a causal effect of the model.

For an exact-input comparison use the owner command from a checkout.

```sh
zmina benchmark run examples/benchmark/cases.json --repeat 2 --timeout 5s -- python3 "$PWD/examples/benchmark/offline.py"
```

The example is synthetic and offline. Provide a trusted adapter for actual candidates. Each call gets a fresh working directory and JSON on stdin containing `input`, the repeat number and `variant` (name, role, model, strategy, team). The adapter implements the named strategy and staffing, writes one JSON object with a string `answer` and optional integer `cost_micros` in millionths of a dollar. The caller supplies the executable after `--`. The process inherits the caller's environment and can spend money or write outside its directory. Use disposable fixtures, avoid side effects, and review the call count (cases × variants × repeats) before running.

The grader withholds expected answers, rotates trial order and checks exact strings. It reports per-trial hashes, elapsed time, cost and failures. Recommendations require two distinct fixtures within a workload and no adapter errors. Among fully passing variants, reported cost breaks a tie only when complete and unequal. To isolate one factor, hold every other field constant. Repeated trials check stability without creating new cases. A recommendation describes the supplied workload only.
