<!-- otelsight-diff -->
### <img src="https://otelsight.io/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top"> otelsight diff

**1 of 2 pipelines changed**. Records out: 81 → 317 (+291%).

> [!WARNING]
> **2 fail-on rules triggered**
> - metrics/red: metric series out grew 1966.7% (more than 50%)
> - metrics/red: cardinality warning on user.id

> [!IMPORTANT]
> **Review before merging**
> - **High cardinality** in `metrics/red`: `user.id` (record) went from 0 to 60 distinct values
> - **More series** in `metrics/red`: 6 → 124 (+1967%)

| Pipeline | Records out | Output size | Series out |
|---|--:|--:|--:|
| metrics/red | 12 → 248 (+1967%) | 3.1 kB → 71.9 kB (+2256%) | 6 → 124 (+1967%) |
| traces | 69 | 17.1 kB |  |

<sub>Simulated: `spanmetrics` on a fake clock. Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered.</sub>

<details><summary><b>metrics/red</b>: 236 new records, 12 records changed, 1 attribute added</summary>

- **Records out:** 12 → 248 (+1967%), from 73 in
- **Output size:** 3.1 kB → 71.9 kB (+2256%)
- **Series out:** 6 → 124 (+1967%)
- **Attributes added:**
  - record: `user.id`

**Changed records** (before, after):

```diff
- {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"http.route","value":{"stringValue":"/api/orders/{id}"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_SERVER"}},{"key":"span.name","value":{"stringValue":"GET /api/orders/{id}"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
+ {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"http.route","value":{"stringValue":"/api/orders/{id}"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_SERVER"}},{"key":"span.name","value":{"stringValue":"GET /api/orders/{id}"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}},{"key":"user.id","value":{"stringValue":"user-001"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
- {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_CLIENT"}},{"key":"span.name","value":{"stringValue":"INSERT payments"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_ERROR"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
+ {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"http.route","value":{"stringValue":"/api/orders/{id}"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_SERVER"}},{"key":"span.name","value":{"stringValue":"GET /api/orders/{id}"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}},{"key":"user.id","value":{"stringValue":"user-002"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
- {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_CLIENT"}},{"key":"span.name","value":{"stringValue":"SELECT orders"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
+ {"metric":"red.duration","record":{"attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"http.route","value":{"stringValue":"/api/orders/{id}"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_SERVER"}},{"key":"span.name","value":{"stringValue":"GET /api/orders/{id}"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}},{"key":"user.id","value":{"stringValue":"user-003"}}],"bucketCounts":["0","0","0","0"],"explicitBounds":[10,100,1000],"startTimeUnixNano":"1735689600000000000","sum":0,"timeUnixNano":"1735689660000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
```

</details>

<sub>otelsight dev on Collector v0.166.0. This comment is updated on every push.</sub>
