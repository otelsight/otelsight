<!-- pipetest-diff -->
### pipetest diff

**1 pipeline compared, 1 changed. Records out 14 → 2 (-86%).**

| pipeline | records out | bytes | attrs | warnings |
|---|---|---|---|---|
| logs/app | 14 → 2 (-86%) | -82% | -5 |  |
| traces | no fixtures |  |  |  |

<details><summary>logs/app</summary>

- records in: 28; out: 14 → 2; 0 changed, 12 dropped, 0 new
- OTLP bytes: 3252 → 572
- attributes removed: `http.request.method` (record), `http.response.status_code` (record), `order.id` (record), `url.path` (record), `user.email` (record)

</details>

<sub>pipetest dev on Collector v0.166.0. This comment is updated on every push.</sub>
