# Order Processing Pipeline

External clients submit checkout requests over HTTPS to the **API Gateway**.
The API Gateway synchronously validates bearer tokens with the **Auth Service** before accepting any order.
Once authenticated, the API Gateway publishes an `OrderCreated` event to the **Message Queue** and returns `202 Accepted` to the client.
The **Order Worker** consumes `OrderCreated` messages from the Message Queue, validates inventory, and writes committed order records to **PostgreSQL**.
If a transient downstream or database error occurs, the Order Worker routes the failed message into an **Async Retry Loop** (delayed retry queue with exponential backoff) back into the Message Queue for redelivery.
