# Launcher benchmarks

Measure release builds on the same machine and compare output byte for byte
before timing. The baseline is `cf8975d` with Blood 0.0.22 on Linux x86-64.
Production size is 1,047 lines in `src/*.blood` excluding `*_tests.blood`,
or 947 lines excluding blank lines and full-line Blood comments.

## Workloads

- **Flat** uses 2,048 folders named `project-NNNN` under one root. Every
  third Git HEAD points to `feat/search-NNNN`. The others point to `main`.
- **Glob** uses 2,048 roots named `project-NNNN` under a quoted `groups/*`.
  Each contains one linked worktree named `feature-NNNN` on `feat/search-NNNN`.

Use warm filesystem caches. Time `--list` and `--list -q search` with
`hyperfine -N`. For the picker use a 110 × 36 pseudo-terminal, redirect
stdout, reply to the paste and cursor probes with paste off and position
1,1, then type `search` at the first frame. Measure from exec to the
first frame and from input to the updated frame separately.

## Baseline

Median wall time in milliseconds over 15 runs.

| Workload | List | Filtered list | First frame | Search |
| --- | ---: | ---: | ---: | ---: |
| Flat | 3.36 | 7.72 | 7.18 | 0.39 |
| Glob | 47.98 | 54.34 | 54.54 | 0.68 |

The glob scan made 22,528 `readlink` calls to resolve the same ancestors
repeatedly. Deduplication and root labels both compared all root pairs.
Without a cursor reply the picker also waited 40 ms after scanning.
