# Outbound Webhook Delivery Pipeline

1. **Event Producer** emits domain events when billing or order state changes.
2. **Signing Service** attaches an HMAC-SHA256 signature and timestamp header to each payload.
3. Signed events are enqueued into the **Delivery Queue**.
4. **Dispatcher Workers** pull batches from the Delivery Queue and POST payloads to the **Customer Endpoint** with a 5-second timeout.
5. On `2xx`, delivery is marked complete. On `5xx` or timeout, the Dispatcher Worker schedules the event into the **Exponential Retry Queue**, which feeds back into the Delivery Queue up to 6 attempts.
6. Events that exhaust all retries or receive permanent `4xx` responses are archived in the **Dead-Letter Store** for operator inspection.
