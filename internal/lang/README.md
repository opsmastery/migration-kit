# Datadog Query Parser

This package implements a parser for Datadog query strings that converts them into the canonical IR expression tree format.

## Features

- Parses simple metric queries like `system.cpu.user{host:host1}`
- Parses function-based queries like `avg:sum:system.cpu.user{host:host1}`  
- Parses time window queries like `last_1h:sum:system.cpu.user{host:host1}`
- Handles complex nested queries with multiple functions and time windows
- Extracts metric names and tags from queries
- Provides proper error handling for malformed queries

## Usage

```go
expr, err := lang.ParseDatadogQuery("avg:last_1h:system.cpu.user{host:host1}")
if err != nil {
    // handle error
}

// Use the parsed expression in the IR format
fmt.Printf("Metric: %s\n", expr.Name)
fmt.Printf("Kind: %s\n", expr.Kind)
```

## Supported Query Patterns

### Simple Metrics
- `system.cpu.user{host:host1}`

### Functions
- `avg:sum:system.cpu.user{host:host1}`
- `min:count:system.cpu.user{host:host1}`
- `last_1h:sum:system.cpu.user{host:host1}`

### Complex Queries
- `avg:last_1h:system.cpu.user{host:host1,env:prod}`

## IR Expression Structure

The parser generates expressions with the following structure:
- `ExprKind`: Either `metric`, `func`, or other node types
- `Name`: The function or metric name 
- `Value`: The original query string
- `Args`: Child expressions (for functions)
- `Labels`: Key-value pairs from tags and metadata

## Testing

Run the tests with:
```bash
go test ./internal/lang/
```

The parser includes comprehensive tests covering various query formats and edge cases.