// Command datadogq_demo prints the IR tree for a few Datadog queries.
//
//	go run ./cmd/datadogq_demo                       # built-in examples
//	go run ./cmd/datadogq_demo 'sum:a{env:prod}'     # your own queries
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/opsmastery/migration-kit/internal/lang"
)

var examples = []string{
	"sum:system.cpu.user{env:prod} by {host}",
	"avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 80",
	"sum:http.requests{*}.as_count().rollup(sum, 60)",
	"(sum:errors{*} / sum:requests{*}) * 100",
	"sum:system.cpu.user{!env:prod}", // unsupported: shows the error path
}

func main() {
	queries := os.Args[1:]
	if len(queries) == 0 {
		queries = examples
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	failed := false
	for _, q := range queries {
		fmt.Printf("query: %s\n", q)
		expr, err := lang.ParseDatadogQuery(q)
		if err != nil {
			fmt.Printf("error: %v\n\n", err)
			failed = true
			continue
		}
		if err := enc.Encode(expr); err != nil {
			fmt.Printf("error: %v\n", err)
			failed = true
		}
		fmt.Println()
	}
	if failed && len(os.Args) > 1 {
		os.Exit(1)
	}
}
