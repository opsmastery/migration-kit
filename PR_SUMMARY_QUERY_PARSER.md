# Pull Request: Datadog Query Parser Implementation

## Summary

This PR implements the Datadog query parser as part of Milestone 1 (M1) in the Observability Migration Kit development plan. It adds the capability to parse Datadog query strings and convert them into the canonical IR expression tree format, which is a critical step for translating queries to open formats.

## Changes Made

### Core Implementation
- **New package**: `internal/lang/datadogq` with complete Datadog query parser implementation
- **Query parsing**:
  - Simple metric queries like `system.cpu.user{host:host1}`
  - Function-based queries like `avg:sum:system.cpu.user{host:host1}`  
  - Time window queries like `last_1h:sum:system.cpu.user{host:host1}`
  - Complex nested queries with multiple functions and time windows
- **IR Expression tree** generation following the canonical format

### Integration with Datadog Reader
- Updated `internal/source/datadog/datadog_convert.go` to use the new parser
- Enhanced query parsing in monitor, dashboard, and SLO conversion functions
- Added proper error handling for failed parsing attempts
- Maintained backward compatibility by keeping raw queries

### Testing & Documentation
- Comprehensive unit tests in `internal/lang/datadogq_test.go`
- Demo functionality in `internal/lang/datadogq_demo.go` 
- Detailed README documentation in `internal/lang/README.md`
- Test fixtures in `testdata/datadog-query-parser.md`

## Key Features

### Query Support
1. **Simple metrics**: `system.cpu.user{host:host1}`
2. **Function expressions**: `avg:sum:system.cpu.user{host:host1}`
3. **Time windows**: `last_1h:sum:system.cpu.user{host:host1}`
4. **Complex nested queries**: `avg:last_1h:system.cpu.user{host:host1,env:prod}`

### IR Expression Structure
The parser generates expressions with:
- `ExprKind`: Either `metric`, `func`, or other node types
- `Name`: The function or metric name 
- `Value`: The original query string
- `Args`: Child expressions (for functions)
- `Labels`: Key-value pairs from tags and metadata

## Usage Examples

```go
// Parse a simple metric
expr, err := lang.ParseDatadogQuery("system.cpu.user{host:host1}")

// Parse a function with time window
expr, err := lang.ParseDatadogQuery("avg:last_1h:system.cpu.user{host:host1}")

// Use in the IR format
fmt.Printf("Metric: %s\n", expr.Name)
fmt.Printf("Kind: %s\n", expr.Kind)
```

## Integration with Existing Code

The parser is automatically integrated into the Datadog reader:
- When converting monitors, dashboards, and SLOs to IR assets
- The parser attempts to parse queries during conversion
- If parsing succeeds, the IR expression tree is populated
- If parsing fails, an error note is added to the asset
- Raw queries are preserved for debugging and future parsing

## Testing

Run tests with:
```bash
make test
```

Run demo with:
```bash
make demo
```

The parser includes comprehensive tests covering various query formats and edge cases.