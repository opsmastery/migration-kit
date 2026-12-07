# Datadog Query Parser Examples

## Simple Metrics
```
system.cpu.user{host:host1}
```

## Functions
```
avg:sum:system.cpu.user{host:host1}
```

## Time Windows
```
last_1h:sum:system.cpu.user{host:host1}
```

## Complex Queries
```
avg:last_1h:system.cpu.user{host:host1,env:prod}
```

## Expected Parsed Structure

For `avg:last_1h:system.cpu.user{host:host1,env:prod}`:
```json
{
  "kind": "func",
  "name": "avg",
  "value": "avg:last_1h:system.cpu.user{host:host1,env:prod}",
  "args": [
    {
      "kind": "func",
      "name": "last_1h",
      "value": "last_1h:system.cpu.user{host:host1,env:prod}",
      "args": [
        {
          "kind": "metric",
          "name": "system.cpu.user",
          "value": "system.cpu.user{host:host1,env:prod}",
          "labels": {
            "host": "host1",
            "env": "prod"
          }
        }
      ],
      "labels": {
        "time_window": "1h"
      }
    }
  ],
  "labels": {}
}
```