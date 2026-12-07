// Package lang holds hand-written query parsers for various observability formats.
package lang

import (
	"fmt"
	"os"
)

// DemoDatadogQueryParser is a simple demo function to test parsing functionality
func DemoDatadogQueryParser() {
	fmt.Println("=== Datadog Query Parser Demo ===")
	
	queries := []string{
		"system.cpu.user{host:host1}",
		"avg:sum:system.cpu.user{host:host1}",
		"last_1h:sum:system.cpu.user{host:host1}",
		"avg:last_1h:system.cpu.user{host:host1,env:prod}",
	}

	for _, query := range queries {
		fmt.Printf("\nParsing: %s\n", query)
		
		expr, err := ParseDatadogQuery(query)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			continue
		}
		
		fmt.Printf("Parsed successfully!\n")
		fmt.Printf("Kind: %s\n", expr.Kind)
		fmt.Printf("Name: %s\n", expr.Name)
		fmt.Printf("Value: %s\n", expr.Value)
		
		if expr.Args != nil {
			fmt.Printf("Args count: %d\n", len(expr.Args))
		}
		
		if expr.Labels != nil {
			fmt.Printf("Labels: %v\n", expr.Labels)
		}
	}
	
	fmt.Println("\n=== Demo complete ===")
}

// TestAllDatadogQueries runs the parser on a set of example queries
func TestAllDatadogQueries() {
	queries := []string{
		"system.cpu.user{host:host1}",
		"sum:system.cpu.user{host:host1}",
		"avg:sum:system.cpu.user{host:host1}",
		"min:count:system.cpu.user{host:host1}",
		"last_1h:sum:system.cpu.user{host:host1}",
		"last_5m:system.cpu.user{host:host1,env:prod}",
		"avg:last_1d:system.cpu.user{host:host1}",
		"p95:system.cpu.user{host:host1}",
		"percentile:95:system.cpu.user{host:host1}",
	}

	fmt.Println("Testing Datadog query parsing...")
	
	for _, query := range queries {
		fmt.Printf("\nQuery: %s\n", query)
		
		expr, err := ParseDatadogQuery(query)
		if err != nil {
			fmt.Printf("  Error: %v\n", err)
		} else {
			fmt.Printf("  Success! Kind: %s, Name: %s\n", expr.Kind, expr.Name)
		}
	}
	
	fmt.Println("\nTest complete.")
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "demo" {
		DemoDatadogQueryParser()
	} else {
		TestAllDatadogQueries()
	}
}