package api

import (
	"net/http"
	"strings"
)

// openAPISpec returns the OpenAPI 3.1 description of every route served by
// Routes. It is built in Go (rather than committed as a static file) so the
// route-coverage test in openapi_test.go can compare it against the live mux
// and fail if the two drift.
func openAPISpec() map[string]any {
	paths := openAPIPaths()
	// Every /api/ route requires one of the two credentials (authentication is
	// on by default). The spec records both so a generated client can offer them.
	for path, item := range paths {
		if !strings.HasPrefix(path, "/api/") {
			continue
		}
		pathItem, ok := item.(map[string]any)
		if !ok {
			continue
		}
		op, ok := pathItem["get"].(map[string]any)
		if !ok {
			continue
		}
		op["security"] = []map[string]any{
			{"bearerAuth": []string{}},
			{"apiKeyAuth": []string{}},
		}
		if responses, ok := op["responses"].(map[string]any); ok {
			responses["401"] = problemResponse()
		}
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "Tuitio Backend API",
			"version":     "1.0.0",
			"description": "Indexer and REST API for Tuitio, a milestone-gated tuition escrow on Stellar (testnet).",
		},
		"servers": []map[string]any{
			{"url": "/", "description": "This service"},
		},
		"paths": paths,
		"components": map[string]any{
			"schemas": openAPISchemas(),
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "JWT",
					"description":  "RS256 JWT verified against the configured JWKS endpoint.",
				},
				"apiKeyAuth": map[string]any{
					"type":        "apiKey",
					"in":          "header",
					"name":        "X-API-Key",
					"description": "API key looked up in the api_keys table.",
				},
			},
		},
	}
}

func openAPIPaths() map[string]any {
	return map[string]any{
		"/": map[string]any{
			"get": map[string]any{
				"summary":     "Service descriptor",
				"operationId": "getRoot",
				"responses":   map[string]any{"200": responseRef("ServiceDescriptor")},
			},
		},
		"/healthz": map[string]any{
			"get": map[string]any{
				"summary":     "Liveness probe (process up, database reachable)",
				"operationId": "getHealthz",
				"responses": map[string]any{
					"200": responseRef("Status"),
					"503": errorResponse(),
				},
			},
		},
		"/readyz": map[string]any{
			"get": map[string]any{
				"summary":     "Readiness probe (database reachable and indexer fresh)",
				"operationId": "getReadyz",
				"responses": map[string]any{
					"200": responseRef("Readiness"),
					"503": responseRef("Readiness"),
				},
			},
		},
		"/api/institutions": map[string]any{
			"get": map[string]any{
				"summary":     "List all registered institutions",
				"operationId": "listInstitutions",
				"parameters":  paginationParams(),
				"responses":   map[string]any{"200": responseRef("InstitutionPage"), "400": errorResponse(), "504": errorResponse()},
			},
		},
		"/api/institutions/{address}": map[string]any{
			"get": map[string]any{
				"summary":     "Get a single institution by Stellar address",
				"operationId": "getInstitution",
				"parameters":  []map[string]any{pathParam("address", "Stellar account address of the institution")},
				"responses": map[string]any{
					"200": responseRef("Institution"),
					"404": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/institutions/{address}/stats": map[string]any{
			"get": map[string]any{
				"summary":     "Per-institution grant and term totals aggregated in SQL",
				"operationId": "getInstitutionStats",
				"parameters":  []map[string]any{pathParam("address", "Stellar account address of the institution")},
				"responses": map[string]any{
					"200": responseRef("InstitutionStats"),
					"404": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/institutions/{address}/reviews": map[string]any{
			"get": map[string]any{
				"summary":     "List reviews and cached rating for an institution",
				"operationId": "listInstitutionReviews",
				"parameters":  []map[string]any{pathParam("address", "Stellar account address of the institution")},
				"responses": map[string]any{
					"200": map[string]any{"description": "Institution reviews and cached rating"},
					"404": errorResponse(),
				},
			},
			"post": map[string]any{
				"summary":     "Submit a sponsor review",
				"operationId": "submitInstitutionReview",
				"parameters":  []map[string]any{pathParam("address", "Stellar account address of the institution")},
				"responses": map[string]any{
					"201": map[string]any{"description": "Review created"},
					"400": errorResponse(),
					"403": errorResponse(),
					"409": errorResponse(),
				},
			},
		},
		"/api/reviews": map[string]any{
			"post": map[string]any{
				"summary":     "Submit an institution review",
				"operationId": "submitReview",
				"responses": map[string]any{
					"201": map[string]any{"description": "Review created"},
					"400": errorResponse(),
					"403": errorResponse(),
					"409": errorResponse(),
				},
			},
		},
		"/api/grants": map[string]any{
			"get": map[string]any{
				"summary":     "List grants, optionally filtered",
				"operationId": "listGrants",
				"parameters": []map[string]any{
					queryParam("sponsor", "Filter by sponsor Stellar address"),
					queryParam("institution", "Filter by institution Stellar address"),
					queryParam("status", "Filter by grant status (e.g. active)"),
					pageLimitParam(),
					queryParam("cursor", "Opaque cursor returned as next_cursor on the previous page"),
				},
				"responses": map[string]any{"200": responseRef("GrantPage"), "400": errorResponse(), "504": errorResponse()},
			},
		},
		"/api/grants/due": map[string]any{
			"get": map[string]any{
				"summary":     "Settlement queue: terms releasable now",
				"operationId": "listDueTerms",
				"parameters": []map[string]any{
					integerQueryParam("as_of", "Non-negative Unix timestamp to evaluate against (default: now)", map[string]any{"type": "integer", "format": "int64", "minimum": 0}),
					pageLimitParam(),
				},
				"responses": map[string]any{
					"200": responseRef("DueTerms"),
					"400": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/grants/{id}": map[string]any{
			"get": map[string]any{
				"summary":     "Get a single grant by id",
				"operationId": "getGrant",
				"parameters":  []map[string]any{pathParam("id", "Numeric grant id")},
				"responses": map[string]any{
					"200": responseRef("Grant"),
					"400": errorResponse(),
					"404": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/grants/{id}/terms": map[string]any{
			"get": map[string]any{
				"summary":     "List the milestone terms of a grant",
				"operationId": "listTerms",
				"parameters":  []map[string]any{pathParam("id", "Numeric grant id")},
				"responses": map[string]any{
					"200": responseRef("Terms"),
					"400": errorResponse(),
					"404": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/grants/{id}/lifecycle": map[string]any{
			"get": map[string]any{
				"summary":     "Grant and term state transitions in chain order",
				"operationId": "getGrantLifecycle",
				"parameters":  []map[string]any{pathParam("id", "Numeric grant id")},
				"responses": map[string]any{
					"200": responseRef("GrantLifecycle"),
					"400": errorResponse(),
					"404": errorResponse(),
					"504": errorResponse(),
				},
			},
		},
		"/api/grants/{id}/terms/{index}": map[string]any{
			"get": map[string]any{
				"summary":     "Get one milestone term with release eligibility",
				"operationId": "getTerm",
				"parameters": []map[string]any{
					pathParam("id", "Numeric grant id"),
					pathParam("index", "Zero-based term index"),
				},
				"responses": map[string]any{
					"200": responseRef("TermDetail"),
					"400": errorResponse(),
					"404": errorResponse(),
				},
			},
		},
		"/api/activity": map[string]any{
			"get": map[string]any{
				"summary":     "Recent indexed activity",
				"operationId": "listActivity",
				"parameters":  paginationParams(),
				"responses":   map[string]any{"200": responseRef("ActivityPage"), "400": errorResponse(), "504": errorResponse()},
			},
		},
		"/api/activity/stream": map[string]any{
			"get": map[string]any{
				"summary":     "Server-Sent Events stream of live indexed activity",
				"operationId": "streamActivity",
				"responses": map[string]any{
					"200": map[string]any{
						"description": "A text/event-stream of activity events",
						"content": map[string]any{
							"text/event-stream": map[string]any{
								"schema": map[string]any{"type": "string"},
							},
						},
					},
					"503": errorResponse(),
				},
			},
		},
		"/api/subscriptions": map[string]any{
			"get": map[string]any{
				"summary":     "List subscriptions, optionally filtered by subscriber address",
				"operationId": "listSubscriptions",
				"parameters":  []map[string]any{queryParam("address", "Filter by subscriber Stellar address")},
				"responses":   map[string]any{"200": responseRef("SubscriptionList")},
			},
			"post": map[string]any{
				"summary":     "Subscribe an address to updates on a grant or institution",
				"operationId": "createSubscription",
				"requestBody": map[string]any{
					"required": true,
					"content": map[string]any{
						"application/json": map[string]any{
							"schema": map[string]any{"$ref": "#/components/schemas/SubscriptionRequest"},
						},
					},
				},
				"responses": map[string]any{
					"200": responseRef("Subscription"),
					"201": responseRef("Subscription"),
					"400": errorResponse(),
					"404": errorResponse(),
				},
			},
		},
		"/api/subscriptions/{id}": map[string]any{
			"delete": map[string]any{
				"summary":     "Unsubscribe by deleting a subscription",
				"operationId": "deleteSubscription",
				"parameters":  []map[string]any{pathParam("id", "Numeric subscription id")},
				"responses": map[string]any{
					"204": map[string]any{"description": "Subscription deleted"},
					"400": errorResponse(),
					"404": errorResponse(),
				},
			},
		},
		"/api/subscriptions/stream": map[string]any{
			"get": map[string]any{
				"summary":     "Server-Sent Events stream of queued notifications for a subscriber",
				"operationId": "streamSubscriptionNotifications",
				"parameters":  []map[string]any{queryParam("address", "Subscriber Stellar address")},
				"responses": map[string]any{
					"200": map[string]any{
						"description": "A text/event-stream of notification events",
						"content": map[string]any{
							"text/event-stream": map[string]any{
								"schema": map[string]any{"type": "string"},
							},
						},
					},
					"400": errorResponse(),
					"503": errorResponse(),
				},
			},
		},
		"/api/stats": map[string]any{
			"get": map[string]any{
				"summary":     "Aggregate counts across the read model",
				"operationId": "getStats",
				"responses": map[string]any{
					"200": responseRef("Stats"),
					"504": errorResponse(),
				},
			},
		},
		"/api/indexer": map[string]any{
			"get": map[string]any{
				"summary":     "Indexer progress and skipped-history report",
				"operationId": "getIndexerStatus",
				"responses": map[string]any{
					"200": responseRef("IndexerStatus"),
					"504": errorResponse(),
				},
			},
		},
		"/openapi.json": map[string]any{
			"get": map[string]any{
				"summary":     "This OpenAPI 3.1 document",
				"operationId": "getOpenAPI",
				"responses": map[string]any{
					"200": map[string]any{
						"description": "OpenAPI 3.1 document",
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{"type": "object"},
							},
						},
					},
				},
			},
		},
	}
}

func openAPISchemas() map[string]any {
	str := func() map[string]any { return map[string]any{"type": "string"} }
	integer := func() map[string]any { return map[string]any{"type": "integer"} }
	integer64 := func() map[string]any { return map[string]any{"type": "integer", "format": "int64"} }
	return map[string]any{
		"Error": map[string]any{
			"type":       "object",
			"properties": map[string]any{"error": str()},
		},
		"Problem": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":   str(),
				"title":  str(),
				"status": integer(),
				"detail": str(),
			},
		},
		"Status": map[string]any{
			"type":       "object",
			"properties": map[string]any{"status": str()},
		},
		"Readiness": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status":        str(),
				"reason":        str(),
				"lag_ledgers":   integer64(),
				"stale_seconds": nullable("integer", "int64"),
			},
		},
		"ServiceDescriptor": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"service":     str(),
				"description": str(),
				"network":     str(),
				"endpoints":   map[string]any{"type": "array", "items": str()},
				"app":         str(),
				"repository":  str(),
			},
		},
		"Institution": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address":       str(),
				"payout":        str(),
				"name":          str(),
				"country":       str(),
				"status":        str(),
				"registered_at": integer64(),
			},
		},
		"InstitutionPage": pageOf("Institution"),
		"InstitutionStats": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address":        str(),
				"grants_total":   integer(),
				"terms_released": integer(),
				"terms_refunded": integer(),
				"total_released": integer64(),
				"dispute_rate":   map[string]any{"type": "number"},
			},
		},
		"Grant": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer64(),
				"sponsor":       str(),
				"beneficiary":   str(),
				"institution":   str(),
				"token":         str(),
				"term_amount":   integer64(),
				"terms_total":   integer(),
				"next_term":     integer(),
				"status":        str(),
				"created_at":    integer64(),
				"locked_amount": integer64(),
			},
		},
		"GrantPage": pageOf("Grant"),
		"DueTerm": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer64(),
				"term_index":    integer(),
				"release_after": integer64(),
				"institution":   str(),
				"term_amount":   integer64(),
				"token":         str(),
			},
		},
		"DueTerms": map[string]any{
			"type":     "object",
			"required": []string{"items", "as_of"},
			"properties": map[string]any{
				"items": arrayOf("DueTerm"),
				"as_of": integer64(),
			},
		},
		"Term": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer64(),
				"term_index":    integer(),
				"status":        str(),
				"attested_at":   integer64(),
				"release_after": integer64(),
			},
		},
		"Terms": arrayOf("Term"),
		"GrantLifecycleTransition": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entity":           str(),
				"term_index":       nullable("integer", ""),
				"from_state":       nullable("string", ""),
				"to_state":         str(),
				"timestamp":        map[string]any{"type": "string", "format": "date-time"},
				"timestamp_source": str(),
				"actor":            nullable("string", ""),
				"duration_seconds": nullable("integer", ""),
				"ledger":           integer(),
				"event":            str(),
				"tx_hash":          str(),
			},
		},
		"GrantLifecycle": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":    integer(),
				"transitions": arrayOf("GrantLifecycleTransition"),
			},
		},
		"TermDetail": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":         integer(),
				"term_index":       integer(),
				"amount":           integer(),
				"status":           str(),
				"attested_at":      integer(),
				"dispute_window":   integer(),
				"release_after":    integer(),
				"release_eligible": map[string]any{"type": "boolean"},
			},
		},
		"Activity": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"event_id":         str(),
				"ledger":           integer64(),
				"ledger_closed_at": nullable("string", "date-time"),
				"tx_hash":          str(),
				"contract":         str(),
				"event":            str(),
				"payload":          map[string]any{},
				"seen_at":          map[string]any{"type": "string", "format": "date-time"},
				"event_xdr":        str(),
			},
		},
		"ActivityList": arrayOf("Activity"),
		"SubscriptionRequest": map[string]any{
			"type":     "object",
			"required": []string{"address", "target_type", "target_id", "channel"},
			"properties": map[string]any{
				"address":     str(),
				"target_type": str(),
				"target_id":   str(),
				"channel":     str(),
				"webhook_url": str(),
			},
		},
		"Subscription": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":          integer(),
				"address":     str(),
				"target_type": str(),
				"target_id":   str(),
				"channel":     str(),
				"webhook_url": str(),
				"created_at":  map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"SubscriptionList": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"items": arrayOf("Subscription"),
			},
		},
		"Notification": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":              integer(),
				"subscription_id": integer(),
				"ledger":          integer(),
				"tx_hash":         str(),
				"contract":        str(),
				"event":           str(),
				"payload":         map[string]any{},
				"channel":         str(),
				"webhook_url":     str(),
				"status":          str(),
				"attempts":        integer(),
				"last_error":      str(),
				"created_at":      map[string]any{"type": "string", "format": "date-time"},
				"delivered_at":    nullable("string", "date-time"),
			},
		},
		"ActivityPage": pageOf("Activity"),
		"Stats": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"institutions_total": integer(),
				"institutions_live":  integer(),
				"grants_total":       integer(),
				"grants_active":      integer(),
				"terms_released":     integer(),
				"terms_disputed":     integer(),
				"terms_refunded":     integer(),
			},
		},
		"IndexerStatus": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"cursor_ledger":          integer64(),
				"chain_tip":              integer64(),
				"lag_ledgers":            integer64(),
				"updated_at":             nullable("string", "date-time"),
				"stale_seconds":          nullable("integer", "int64"),
				"last_gap_from":          nullable("integer", "int64"),
				"last_gap_to":            nullable("integer", "int64"),
				"last_gap_at":            nullable("string", "date-time"),
				"last_reconcile_at":      nullable("string", "date-time"),
				"last_reconcile_repairs": nullable("integer", "int64"),
			},
		},
	}
}

func responseRef(ref string) map[string]any {
	return map[string]any{
		"description": "Success",
		"content": map[string]any{
			"application/json": map[string]any{
				"schema": map[string]any{"$ref": "#/components/schemas/" + ref},
			},
		},
	}
}

// problemResponse documents the application/problem+json body returned for a
// rejected credential.
func problemResponse() map[string]any {
	return map[string]any{
		"description": "Authentication required or credentials rejected",
		"content": map[string]any{
			"application/problem+json": map[string]any{
				"schema": map[string]any{"$ref": "#/components/schemas/Problem"},
			},
		},
	}
}

func errorResponse() map[string]any {
	return map[string]any{
		"description": "Error",
		"content": map[string]any{
			"application/json": map[string]any{
				"schema": map[string]any{"$ref": "#/components/schemas/Error"},
			},
		},
	}
}

func queryParam(name, desc string) map[string]any {
	return map[string]any{
		"name":        name,
		"in":          "query",
		"required":    false,
		"description": desc,
		"schema":      map[string]any{"type": "string"},
	}
}

func paginationParams() []map[string]any {
	return []map[string]any{
		pageLimitParam(),
		queryParam("cursor", "Opaque cursor returned as next_cursor on the previous page"),
	}
}

func pageLimitParam() map[string]any {
	return integerQueryParam("limit", "Page size (default 50, maximum 200)", map[string]any{
		"type": "integer", "default": 50, "minimum": 1, "maximum": 200,
	})
}

func integerQueryParam(name, desc string, schema map[string]any) map[string]any {
	return map[string]any{
		"name":        name,
		"in":          "query",
		"required":    false,
		"description": desc,
		"schema":      schema,
	}
}

func pathParam(name, desc string) map[string]any {
	schema := map[string]any{"type": "string"}
	if name == "id" {
		schema = map[string]any{"type": "integer", "format": "int64", "minimum": 0}
	}
	return map[string]any{
		"name":        name,
		"in":          "path",
		"required":    true,
		"description": desc,
		"schema":      schema,
	}
}

func pageOf(ref string) map[string]any {
	return map[string]any{
		"type":     "object",
		"required": []string{"items", "next_cursor", "next_url"},
		"properties": map[string]any{
			"items":       arrayOf(ref),
			"next_cursor": map[string]any{"type": "string"},
			"next_url":    map[string]any{"type": "string", "format": "uri-reference"},
		},
	}
}

func arrayOf(ref string) map[string]any {
	return map[string]any{
		"type":  "array",
		"items": map[string]any{"$ref": "#/components/schemas/" + ref},
	}
}

// nullable returns a 3.1-style nullable type (a union with null).
func nullable(t, format string) map[string]any {
	value := map[string]any{"type": t}
	if format != "" {
		value["format"] = format
	}
	return map[string]any{"anyOf": []any{value, map[string]any{"type": "null"}}}
}

// openapi serves the OpenAPI 3.1 document at GET /openapi.json.
func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, openAPISpec())
}
