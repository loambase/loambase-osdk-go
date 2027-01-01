# LoamBase Ontology SDK for Go (`loambase-osdk-go`)

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

Zero-dependency Go 1.22+ runtime SDK for LoamBase Foundry Ontology APIs. Built exclusively on the Go standard library (`net/http`, `encoding/json`, `context`, `sync`).

## Features

- **Zero third-party dependencies**: Pure Go 1.22+ standard library.
- **Authentication**: Personal Access Token (`PatTokenProvider`) and concurrency-safe OAuth2 `client_credentials` caching & refresh (`ServicePrincipalTokenProvider`).
- **Generic ObjectSet queries (`ObjectSet[T]`)**: Immutable, chainable filter AST (`Eq`, `Ne`, `Gt`, `Gte`, `Lt`, `Lte`, `In`, `Nin`, `Contains`, `StartsWith`, `EndsWith`, `IsNull`, `IsNotNull`, `And`, `Or`, `Not`), sorting, projection, pagination (`FetchPage`, `FetchAll`, `Count`), aggregation (`Aggregate`), and link traversal (`Traverse`).
- **Action 2PC Lifecycle**: `Validate`, `DryRun`, `Stage`, `Commit`, `Rollback`, and `Execute` with automatic cryptographically random hex `Idempotency-Key` generation and single/multi-instance binding.
- **Metrics, TimeSeries & Functions**: Base and derived metric evaluation (`Metrics()`), platform Time-Series Property queries (`TimeSeries()`), and hosted function execution (`Functions()`).
- **CLS Governance & Structured Errors**: `PageResult.MaskedProperties`, safe `FormatMaskedValue` helper, and typed `*osdk.Error` with `IsUnauthorized`, `IsForbidden`, and `IsConflict`.

## Installation

```bash
go get github.com/loambase/loambase-osdk-go
```

## Quick Start

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	osdk "github.com/loambase/loambase-osdk-go"
)

type Equipment struct {
	EquipID     string      `json:"equip_id,omitempty"`
	EquipName   string      `json:"equip_name,omitempty"`
	Status      string      `json:"status,omitempty"`
	OeePct      float64     `json:"oee_pct,omitempty"`
	UnitCostCny json.Number `json:"unit_cost_cny,omitempty"`
}

func main() {
	// Recommended for production: reads LOAMBASE_BASE_URL, LOAMBASE_WORKSPACE_ID,
	// LOAMBASE_CLIENT_ID + LOAMBASE_CLIENT_SECRET (OAuth2 Service Principal) or LOAMBASE_TOKEN (local dev PAT).
	client, err := osdk.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	page, err := osdk.NewObjectSet[Equipment](client, "tck_equipment").
		Where(osdk.And(
			osdk.Eq("status", "RUNNING"),
			osdk.Gte("oee_pct", 80),
		)).
		OrderBy("oee_pct", "DESC").
		Limit(20).
		FetchPage(ctx)
	if err != nil {
		if osdk.IsUnauthorized(err) {
			log.Fatal("invalid token")
		}
		log.Fatal(err)
	}

	fmt.Printf("loaded %d/%d equipment records\n", len(page.Records), page.Total)
}
```

## Testing

```bash
go vet ./...
go test -v ./...
```

## License

Apache License 2.0 — see [LICENSE](LICENSE).
