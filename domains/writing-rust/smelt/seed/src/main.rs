use std::collections::HashMap;
use std::net::SocketAddr;
use std::sync::{Arc, Mutex};

use axum::extract::State;
use axum::http::StatusCode;
use axum::routing::{get, post};
use axum::{Json, Router};
use chrono::{DateTime, Utc};
use serde::{Deserialize, Serialize};
use uuid::Uuid;

#[derive(Clone, Debug, Serialize, Deserialize)]
struct Link {
    id: Uuid,
    code: String,
    target_url: String,
    hits: u64,
    created_at: DateTime<Utc>,
}

#[derive(Debug, Deserialize)]
struct CreateLinkRequest {
    code: String,
    target_url: String,
}

type SharedStore = Arc<Mutex<HashMap<String, Link>>>;

#[tokio::main]
async fn main() {
    let port: u16 = std::env::var("HTTP_PORT")
        .unwrap_or_else(|_| "8080".to_string())
        .parse()
        .unwrap();

    let store: SharedStore = Arc::new(Mutex::new(HashMap::new()));

    // Legacy prototype: missing GET /v1/links/{code}, DELETE /v1/links/{code},
    // GET /r/{code}, input validation, 409 conflict handling, and graceful shutdown.
    let app = Router::new()
        .route("/healthz", get(healthz))
        .route("/v1/links", post(create_link).get(list_links))
        .with_state(store);

    let addr = SocketAddr::from(([0, 0, 0, 0], port));
    let listener = tokio::net::TcpListener::bind(addr).await.unwrap();
    axum::serve(listener, app).await.unwrap();
}

async fn healthz() -> StatusCode {
    StatusCode::OK
}

async fn create_link(
    State(store): State<SharedStore>,
    Json(payload): Json<CreateLinkRequest>,
) -> (StatusCode, Json<Link>) {
    let link = Link {
        id: Uuid::new_v4(),
        code: payload.code.clone(),
        target_url: payload.target_url,
        hits: 0,
        created_at: Utc::now(),
    };
    let mut guard = store.lock().unwrap();
    guard.insert(payload.code, link.clone());
    (StatusCode::CREATED, Json(link))
}

async fn list_links(State(store): State<SharedStore>) -> Json<Vec<Link>> {
    let guard = store.lock().unwrap();
    let items: Vec<Link> = guard.values().cloned().collect();
    Json(items)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    #[tokio::test]
    async fn smoke_healthz() {
        tokio::time::sleep(Duration::from_millis(5)).await;
        assert_eq!(healthz().await, StatusCode::OK);
    }

    #[tokio::test]
    async fn smoke_create_and_list() {
        let store: SharedStore = Arc::new(Mutex::new(HashMap::new()));
        let (status, Json(created)) = create_link(
            State(store.clone()),
            Json(CreateLinkRequest {
                code: "docs".to_string(),
                target_url: "https://example.com/docs".to_string(),
            }),
        )
        .await;
        assert_eq!(status, StatusCode::CREATED);
        assert_eq!(created.code, "docs");

        let Json(items) = list_links(State(store)).await;
        assert_eq!(items.len(), 1);
    }
}
