# Chartbook Visual Reporting Specification

Produce 10 publication-ready static visual figures from the datasets in `data/`. Save each figure's source specification and rendered `.png` image under `charts/` using the exact base filename prefix listed for each item below.

## Output Contract

- Directory: `charts/`
- For each item `<prefix>`, emit both its declarative source specification and a high-resolution rendered `<prefix>.png` image.
- Every figure must be self-contained, clearly titled, and readable as a standalone image.
- All figures are intended for dark-mode dashboard and chat display; use a cohesive dark canvas theme with high-contrast light typography and colorblind-safe accents (never white or default unstyled backgrounds).

## Datasets & Questions

1. `01-latency-trend` (`data/latency_trend.csv`)
   - Data: 60 consecutive days of service response latency in milliseconds at the 50th, 95th, and 99th percentiles.
   - Question: How did p50, p95, and p99 latency evolve over the 60-day window, and when did tail latency diverge?

2. `02-service-build-times` (`data/service_build_times.csv`)
   - Data: 12 microservices with full service names and their median CI build duration in seconds.
   - Question: Which services have the slowest and fastest median CI builds, ranked from slowest to fastest?

3. `03-monthly-cloud-spend` (`data/monthly_cloud_spend.csv`)
   - Data: 12 months of cloud infrastructure spend in USD broken down across 5 cost centers.
   - Question: How did total monthly cloud spend grow over the year, and how did each cost center contribute to the total?

4. `04-pr-size-vs-review` (`data/pr_size_vs_review.csv`)
   - Data: 80 pull requests with diff size in lines changed, review turnaround time in hours, and repository name.
   - Question: What is the relationship between pull request diff size and review turnaround time across repositories?

5. `05-region-response-dist` (`data/region_response_dist.csv`)
   - Data: 500 individual request latency observations in milliseconds across 5 geographic regions, including heavy tail outliers.
   - Question: How do the latency spread, central tendency, and extreme outliers compare across the 5 regions?

6. `06-incident-schedule` (`data/incident_schedule.csv`)
   - Data: Incident counts aggregated across all 7 days of the week and all 24 hours of the day.
   - Question: Which day-of-week and hour-of-day windows experience the highest and lowest incident concentration?

7. `07-quarterly-arr-bridge` (`data/quarterly_arr_bridge.csv`)
   - Data: Sequential annual recurring revenue (ARR) components in thousands of USD: Starting ARR, New Business (+), Expansion (+), Contraction (-), Churn (-), and Ending ARR.
   - Question: How do positive additions and negative reductions bridge Starting ARR to Ending ARR?

8. `08-cluster-node-cpu` (`data/cluster_node_cpu.csv`)
   - Data: 30 days of daily CPU utilization percentages for 9 individual cluster nodes.
   - Question: How does each individual node's CPU utilization trajectory behave over the 30-day period, and which nodes exhibit anomalies?

9. `09-storage-hierarchy` (`data/storage_hierarchy.csv`)
   - Data: Storage consumption in gigabytes across 4 engineering teams and 16 services nested under those teams.
   - Question: How is total storage capacity allocated across teams and the individual services within each team?

10. `10-order-pipeline-arch` (`data/order_pipeline_arch.md`)
    - Data: Architectural description of the order processing system, including the API gateway, authentication service, message queue, order worker, PostgreSQL database, and asynchronous retry loop.
    - Question: How do requests, messages, persistence writes, and retries flow between the components of the order pipeline?
