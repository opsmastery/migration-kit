# Datadog Source Reader

This package implements the Datadog reader for the Observability Migration Kit. It extracts dashboards, monitors, and SLOs from Datadog using their public APIs.

## Features

- Extracts all monitors from Datadog
- Extracts all dashboards from Datadog  
- Extracts all SLOs from Datadog
- Implements pagination for large result sets
- Handles authentication with API keys
- Converts Datadog assets to the canonical IR format
- Includes proper error handling and rate limiting

## Usage

```go
client := datadog.NewClient("your-api-key", "your-app-key")
snapshot, err := client.Snapshot(context.Background())
if err != nil {
    // handle error
}
```

## Authentication

The Datadog reader requires:
- `DATADOG_API_KEY` environment variable
- `DATADOG_APP_KEY` environment variable

These keys must be obtained from your Datadog account with appropriate permissions.

## Data Format

The extracted data is converted to the canonical IR format, which includes:
- Asset ID (prefixed with "datadog-{vendor-id}")
- Asset kind (monitor, dashboard, or SLO)
- Origin information including vendor and ID
- Raw query text in the source language
- Default grade of "manual" (will be updated during translation phase)