---
title: "Expression Variables"
description: "All variables available in expressions."
keywords: "m9m expressions, n8n expression syntax, workflow expressions, variables, functions"
---

# Expression Variables

All variables available in expressions.

## Current Item Variables

### $json

The current item's JSON data:

```javascript
// Item: { "name": "John", "age": 30 }

{{ $json.name }}      // "John"
{{ $json.age }}       // 30
{{ $json }}           // { "name": "John", "age": 30 }
```

### $item

Current item index (0-based):

```javascript
// Processing 3 items

{{ $item }}  // 0, 1, 2 for each item
```

### $binary

Binary data attached to the item:

```javascript
{{ $binary.data.fileName }}    // "document.pdf"
{{ $binary.data.mimeType }}    // "application/pdf"
{{ $binary.data.fileSize }}    // 1024
```

## Input Data Variables

### $input

Access all input data:

```javascript
{{ $input.all() }}            // Array of all input items
{{ $input.first() }}          // First input item
{{ $input.last() }}           // Last input item
{{ $input.item }}             // Current input item
```

Each item holds its data under `json`, and its files under `binary` if it has any:

```javascript
{{ $input.first().json.name }}
```

### $input.all() Example

```javascript
// Sum all values
{{ $input.all().reduce((sum, item) => sum + item.json.value, 0) }}
```

## Node Access Variables

### $node

Access output from any node by name:

```javascript
{{ $node["Node Name"].json.field }}
```

### Examples

```javascript
// Access HTTP Request output
{{ $node["Fetch Users"].json.users }}

// Access Set node output
{{ $node["Format Data"].json.message }}

// Access first item from node
{{ $node["Get Data"].json }}
```

### Multiple Items from Node

```javascript
// Get all items from a node
{{ $node["Fetch Data"].all }}

// Get specific item
{{ $node["Fetch Data"].item(2).json.field }}
```

## Environment Variables

### $env

Access environment variables:

```javascript
{{ $env.API_KEY }}
{{ $env.DATABASE_URL }}
{{ $env.NODE_ENV }}
```

### Usage Example

```json
{
  "parameters": {
    "url": "{{ $env.API_BASE_URL }}/users",
    "headers": {
      "Authorization": "Bearer {{ $env.API_TOKEN }}"
    }
  }
}
```

## Date/Time Variables

### $now

Current date and time, in the workflow's time zone or else the server's:

```javascript
{{ $now }}             // "2024-01-15T10:30:00.000Z"
{{ $now.toMillis() }}  // 1705314600000
```

### $today

Midnight at the start of the current day, in the same time zone as `$now`:

```javascript
{{ $today }}                         // "2024-01-15T00:00:00.000Z"
{{ $today.toFormat("yyyy-MM-dd") }}  // "2024-01-15"
```

### Date formats

`toFormat()` takes [Luxon's format tokens](https://moment.github.io/luxon/#/formatting?id=table-of-tokens), as in n8n. Names of months and days are in English, and text goes in single quotes:

```javascript
{{ $now.toFormat("dd/MM/yyyy") }}                 // "15/01/2024"
{{ $now.toFormat("EEEE, MMMM d 'at' h:mm a") }}   // "Monday, January 15 at 10:30 AM"
{{ $now.toFormat("yyyy-MM-dd'T'HH:mm:ssZZ") }}    // "2024-01-15T10:30:00+00:00"
```

An expression fails if its format uses a token that depends on a locale or on time zone names, such as `D`, `t`, `T`, `f`, `z` or `ZZZZ`.

`formatDate()` formats a date or a timestamp with the same tokens, and `dateFormat()` is an alias of it:

```javascript
{{ formatDate('2024-03-05T14:07:09Z', 'MMM dd, yyyy') }}  // "Mar 05, 2024"
{{ formatDate(now(), 'yyyy-MM-dd HH:mm:ss') }}             // "2024-03-05 14:07:09"
{{ dateFormat(now(), 'EEEE, d MMMM') }}                    // "Tuesday, 5 March"
```

Because the format is read as Luxon tokens, a letter that is also a token has to be quoted, as in `toFormat()`. A workflow that formatted a date with `yyyy-MM-ddTHH:mm:ss` got `2024-03-05T14:07:09` before, because only `yyyy`, `MM`, `dd`, `HH`, `mm` and `ss` were replaced and the `T` was copied through. That same format now fails on the token `T`, and `yyyy-MM-dd'T'HH:mm:ss` gives the same result as before. The same applies to a format such as `MMM dd, yyyy`, which used to come back as `03M 05, 2024` and now gives `Mar 05, 2024`.

## Workflow Variables

### $workflow

Workflow metadata:

```javascript
{{ $workflow.id }}          // Workflow ID
{{ $workflow.name }}        // Workflow name
{{ $workflow.active }}      // Is active
```

### $execution

Current execution info:

```javascript
{{ $execution.id }}         // Execution ID
{{ $execution.mode }}       // "manual" or "trigger"
```

## Parameter Variables

### $parameter

Access node parameters:

```javascript
{{ $parameter.url }}
{{ $parameter.method }}
```

## Position Variables

### $position

Node position in workflow:

```javascript
{{ $position }}  // Node index in execution order
```

## Variable Scope

| Variable | Scope | Description |
|----------|-------|-------------|
| `$json` | Per item | Current item data |
| `$item` | Per item | Item index |
| `$binary` | Per item | Binary data |
| `$input` | Per node | All input items |
| `$node` | Global | Any node's output |
| `$env` | Global | Environment vars |
| `$now` | Global | Current time |
| `$workflow` | Global | Workflow info |
| `$execution` | Global | Execution info |

## Complex Examples

### Conditional Logic

```javascript
{{ $json.status === "active" ? $json.name : "Inactive: " + $json.name }}
```

### Array Operations

```javascript
// Filter and map
{{ $input.all().filter(i => i.json.active).map(i => i.json.name).join(", ") }}
```

### String Building

```javascript
{{ `User ${$json.name} (ID: ${$json.id}) - ${$json.role}` }}
```

### Date Formatting

```javascript
{{ new Date($json.createdAt).toLocaleDateString() }}
```

### Aggregation

```javascript
// Total from all items
{{ $input.all().reduce((sum, i) => sum + i.json.amount, 0) }}
```

## Best Practices

1. **Use descriptive node names** - Makes `$node["Name"]` readable
2. **Check for undefined** - Use `?.` operator
3. **Provide defaults** - Use `??` or `||` operators
4. **Keep expressions simple** - Complex logic goes in Code nodes

## Common Patterns

### Safe Field Access

```javascript
{{ $json.user?.profile?.email ?? "no-email@example.com" }}
```

### Dynamic Field Names

```javascript
{{ $json[$node["Config"].json.fieldName] }}
```

### JSON Stringification

```javascript
{{ JSON.stringify($json.data) }}
```

### Parsing JSON

```javascript
{{ JSON.parse($json.jsonString) }}
```
