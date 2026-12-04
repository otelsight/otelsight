<!-- otelsight-diff -->
### <img src="https://otelsight.io/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top"> otelsight diff

**2 of 2 pipelines changed**. Records out: 81 → 64 (-21%).

> [!WARNING]
> **2 fail-on rules triggered**
> - metrics/red: error records out fell 100.0% (more than 0%)
> - traces: error records out fell 100.0% (more than 0%)

> [!IMPORTANT]
> **Review before merging**
> - **Errors lost** in `metrics/red`: error data points 4 → 0
> - **Errors lost** in `traces`: error spans 3 → 0
> - **Attributes removed** in `traces`: record `db.operation.name`, `db.system.name`, `error.type`, `server.address`

| Pipeline | Records out | Output size | Series out |
|---|--:|--:|--:|
| metrics/red | 12 → 4 (-67%) | 3.1 kB → 1.2 kB (-60%) | 6 → 2 (-67%) |
| traces | 69 → 60 (-13%) | 17.1 kB → 15.3 kB (-10%) |  |

<sub>Simulated: `spanmetrics` on a fake clock. Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered.</sub>

<sub>Fixtures: curated `checkout.otlp.json`.</sub>

<details><summary><b>metrics/red</b>: 8 records dropped, 1 record changed</summary>

- **Records out:** 12 → 4 (-67%), from 73 in
- **Output size:** 3.1 kB → 1.2 kB (-60%)
- **Series out:** 6 → 2 (-67%)

**Changed records** (before, after):

```diff
- {"metric":"red.calls","record":{"asInt":"3","attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_CLIENT"}},{"key":"span.name","value":{"stringValue":"INSERT payments"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_ERROR"}}],"startTimeUnixNano":"1735689600000000000","timeUnixNano":"1735689720000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
+ {"metric":"red.calls","record":{"asInt":"60","attributes":[{"key":"collector.instance.id","value":{"stringValue":"otelsight"}},{"key":"http.route","value":{"stringValue":"/api/orders/{id}"}},{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"span.kind","value":{"stringValue":"SPAN_KIND_SERVER"}},{"key":"span.name","value":{"stringValue":"GET /api/orders/{id}"}},{"key":"status.code","value":{"stringValue":"STATUS_CODE_UNSET"}}],"startTimeUnixNano":"1735689600000000000","timeUnixNano":"1735689720000000000"},"resource":{"attributes":[{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"service.name","value":{"stringValue":"checkout"}}]},"scope":{"name":"spanmetricsconnector"}}
```

</details>

<details><summary><b>traces</b>: 9 records dropped, 4 attributes removed</summary>

- **Records out:** 69 → 60 (-13%), from 73 in
- **Output size:** 17.1 kB → 15.3 kB (-10%)
- **Attributes removed:**
  - record: `db.operation.name`, `db.system.name`, `error.type`, `server.address`

</details>

<sub>otelsight dev on Collector v0.166.0. This comment is updated on every push.</sub>
