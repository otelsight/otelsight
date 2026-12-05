<!-- otelsight-diff -->
### <img src="https://otelsight.io/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top"> otelsight diff

**1 of 1 pipeline changed**. Records out: 14 → 2 (-86%).

> [!IMPORTANT]
> **Review before merging**
> - **Errors lost** in `logs/app`: error logs 2 → 0
> - **Attributes removed** in `logs/app`: record `http.request.method`, `http.response.status_code`, `order.id`, `url.path`, `user.email`

| Pipeline | Records out | Output size |
|---|--:|--:|
| logs/app | 14 → 2 (-86%) | 3.3 kB → 572 B (-82%) |
| traces | no fixtures |  |

<sub>Simulated: `memory_limiter` passed through. Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered.</sub>

<sub>Fixtures: 28 logs from curated `mixed.otlp.json`.</sub>

<details><summary><b>logs/app</b>: 12 records dropped, 5 attributes removed</summary>

- **Records out:** 14 → 2 (-86%), from 28 in
- **Output size:** 3.3 kB → 572 B (-82%)
- **Attributes removed:**
  - record: `http.request.method`, `http.response.status_code`, `order.id`, `url.path`, `user.email`

</details>

<sub>otelsight dev on Collector v0.166.0. This comment is updated on every push.</sub>
