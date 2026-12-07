# Quarterly Platform Reliability & Incident Review Brief

Leadership has requested a concise visual briefing pack for the Q4 Platform Reliability Review. All raw telemetry and system notes for the quarter are provided in `data/`.

## Deliverable

Create a cohesive set of static visual figures saved under `charts/` (each with its declarative source specification and a high-resolution rendered `.png` image). Choose the visual representation that best communicates each part of the story; every figure should be self-contained, clearly titled, and visually consistent across the pack. All figures are intended for dark-mode dashboard and chat display; use a cohesive dark canvas theme with high-contrast light typography and colorblind-safe accents (never white or default unstyled backgrounds).

## Questions the Briefing Pack Must Answer

Using the files in `data/`, ensure the briefing pack visually addresses all of the following:

- **Deployment & Incident Cadence**: How did weekly deployment volume and incident volume move over the 26-week review window?
- **On-Call Concentration Windows**: When during the week (by day of week and hour of day) are alert and error rates most concentrated?
- **Error Budget Accounting**: Starting from the quarterly error budget allocation, how did individual reliability incidents and recovery credits move the budget to its ending balance?
- **Regional Memory Behavior**: Across all 8 production regions over the last 30 days, how did each region's memory utilization evolve and which regions drifted upward?
- **Webhook Delivery Flow**: How do outbound webhook events move from the event producer through signing, queuing, dispatcher workers, customer endpoints, retry handling, and dead-letter storage?
