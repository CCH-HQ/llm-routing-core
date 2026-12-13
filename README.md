# llm-routing-core

A Go library for choosing LLM providers, detecting protocols, and converting
requests, responses and streams. A host supplies the eligible providers,
credentials, health information and request lifecycle. Authentication of
clients, quotas, billing and storage remain in the host.

## Installation

Use the Go version specified in [go.mod](go.mod) or a newer supported toolchain.

```sh
go get github.com/CCH-HQ/llm-routing-core@v0.1.1
```

## Manual routing

`strategy.RankManual` returns indices into the input slice. Smaller priority
numbers go first. Within a priority, `ManualModePriorityWeighted` samples
without replacement in proportion to each score. Supply a unique stable key per
candidate. A fresh seed per request distributes traffic, and reusing the seed
reproduces the ordering for the same inputs.

```go
package main

import (
    "crypto/rand"
    "fmt"

    "github.com/CCH-HQ/llm-routing-core/strategy"
)

func main() {
    candidates := []strategy.ManualCandidate{
        {StableKey: "primary-a", Priority: 1, Weight: 3},
        {StableKey: "primary-b", Priority: 1, Weight: 1},
        {StableKey: "backup", Priority: 2, Weight: 1},
    }
    order := strategy.RankManual(candidates, strategy.ManualModePriorityWeighted, false, rand.Text())
    for _, i := range order {
        fmt.Println(candidates[i].StableKey)
    }
}
```

With `equalIfZero` set to false, zero-weight candidates rank last within their
priority tier. Set it to true for a tier with all zero weights to give each
candidate unit weight. The function returns every candidate, so filter disabled
or forbidden providers before ranking. For deterministic ordering by score,
use `strategy.ManualModeStrictOrder`.

## Integration

- `router.New(options).Select` produces an ordered plan with rejection reasons.
  For manual routing, set `Strategy` to `config.StrategyManual` and
  `SchedulingMode` to `config.SchedulingModePriorityWeighted` on a copy of
  `config.Defaults()`, then pass it in `router.Request.Settings`.
- `bridge.NewRegistry()` installs the built-in adapters for protocol detection.
  Bind the chosen endpoint with `protocol.BindEndpoint`. The `canonical` and
  `convert` packages handle protocol translation.
- `jsondoc`, `jsonview` and `override` support selective reads and edits of
  request bodies. Keep the original bytes alive while using borrowed views.

Run `go test ./...` from the module root to run the standalone tests. See
[LICENSE](LICENSE) and [NOTICE.md](NOTICE.md) for distribution terms.
