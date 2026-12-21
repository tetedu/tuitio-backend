package api

import "net/http"

// openAPISpec returns the OpenAPI 3.1 description of every route served by
// Routes. It is built in Go (rather than committed as a static file) so the
// route-coverage test in openapi_test.go can compare it against the live mux
// and fail if the two drift.
func openAPISpec() map[string]any {
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "Tuitio Backend API",
			"version": "1.0.0",
			"description": "Indexer and REST API for Tuitio, a milestone-gated tuition escrow on Stellar (testnet). " +
				"API versions are selected by URL prefix: /api/v1 (current) and /api/v2 (next breaking-change line). " +
				"The unversioned /api/* prefix is a deprecated alias of /api/v1. " +
				"Deprecation policy: breaking changes ship only under a new version prefix, and a deprecated " +
				"version stays available, unchanged, for a minimum 90-day overlap before removal.",
		},
		"x-deprecation-policy": map[string]any{
			"minimum_overlap_days": 90,
			"summary":              "Breaking changes ship under a new URL prefix (/api/vN). The previous version continues to work unchanged for at least 90 days after the replacement version is published, then is removed.",
			"deprecated_versions": []map[string]any{
				{
					"prefix":      "/api",
					"replaced_by": "/api/v1",
					"note":        "Unversioned /api/* routes are an alias of /api/v1 and are deprecated.",
				},
			},
			"signaling": "Responses on deprecated routes carry a Deprecation header and a Link header with rel=\"successor-version\" pointing at the replacement URL.",
		},
		"servers": []map[string]any{
			{"url": "/", "description": "This service"},
		},
		"paths":      openAPIPaths(),
		"components": map[string]any{"schemas": openAPISchemas()},
	}
}

func openAPIPaths() map[string]any {
	paths := map[string]any{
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
	// The unversioned /api/* routes are a deprecated alias of /api/v1; the
	// versioned prefixes are the supported surface. Operation ids carry a
	// version suffix so they stay unique across the document.
	merge := func(items map[string]any) {
		for p, item := range items {
			paths[p] = item
		}
	}
	merge(apiPathItems("/api", "", true))
	merge(apiPathItems("/api/"+apiVersionV1, "V1", false))
	merge(apiPathItems("/api/"+apiVersionV2, "V2", false))
	return paths
}

// apiPathItems returns the OpenAPI path items for one API prefix (/api,
// /api/v1 or /api/v2). opSuffix keeps operationIds unique across versions.
func apiPathItems(prefix, opSuffix string, deprecated bool) map[string]any {
	op := func(id, summary string, params []map[string]any, responses map[string]any) map[string]any {
		m := map[string]any{
			"summary":     summary,
			"operationId": id + opSuffix,
			"responses":   responses,
		}
		if params != nil {
			m["parameters"] = params
		}
		if deprecated {
			m["deprecated"] = true
		}
		return m
	}
	streamOK := map[string]any{
		"description": "A text/event-stream of activity events",
		"content": map[string]any{
			"text/event-stream": map[string]any{
				"schema": map[string]any{"type": "string"},
			},
		},
	}
	return map[string]any{
		prefix + "/institutions": map[string]any{
			"get": op("listInstitutions", "List all registered institutions", nil,
				map[string]any{"200": responseRef("Institutions")}),
		},
		prefix + "/institutions/{address}": map[string]any{
			"get": op("getInstitution", "Get a single institution by Stellar address",
				[]map[string]any{pathParam("address", "Stellar account address of the institution")},
				map[string]any{
					"200": responseRef("Institution"),
					"404": errorResponse(),
				}),
		},
		prefix + "/institutions/{address}/stats": map[string]any{
			"get": op("getInstitutionStats", "Per-institution grant and term totals aggregated in SQL",
				[]map[string]any{pathParam("address", "Stellar account address of the institution")},
				map[string]any{
					"200": responseRef("InstitutionStats"),
					"404": errorResponse(),
				}),
		},
		prefix + "/grants": map[string]any{
			"get": op("listGrants", "List grants, optionally filtered",
				[]map[string]any{
					queryParam("sponsor", "Filter by sponsor Stellar address"),
					queryParam("institution", "Filter by institution Stellar address"),
					queryParam("status", "Filter by grant status (e.g. active)"),
				},
				map[string]any{"200": responseRef("Grants")}),
		},
		prefix + "/grants/due": map[string]any{
			"get": op("listDueTerms", "Settlement queue: terms releasable now",
				[]map[string]any{
					queryParam("as_of", "Unix timestamp to evaluate against (default: now)"),
					queryParam("limit", "Maximum number of entries to return (default 50)"),
				},
				map[string]any{
					"200": responseRef("DueTerms"),
					"400": errorResponse(),
				}),
		},
		prefix + "/grants/{id}": map[string]any{
			"get": op("getGrant", "Get a single grant by id",
				[]map[string]any{pathParam("id", "Numeric grant id")},
				map[string]any{
					"200": responseRef("Grant"),
					"400": errorResponse(),
					"404": errorResponse(),
				}),
		},
		prefix + "/grants/{id}/terms": map[string]any{
			"get": op("listTerms", "List the milestone terms of a grant",
				[]map[string]any{pathParam("id", "Numeric grant id")},
				map[string]any{
					"200": responseRef("Terms"),
					"400": errorResponse(),
					"404": errorResponse(),
				}),
		},
		prefix + "/activity": map[string]any{
			"get": op("listActivity", "Recent indexed activity",
				[]map[string]any{queryParam("limit", "Maximum number of events to return (default 50)")},
				map[string]any{"200": responseRef("ActivityList")}),
		},
		prefix + "/activity/stream": map[string]any{
			"get": op("streamActivity", "Server-Sent Events stream of live indexed activity", nil,
				map[string]any{
					"200": streamOK,
					"503": errorResponse(),
				}),
		},
		prefix + "/stats": map[string]any{
			"get": op("getStats", "Aggregate counts across the read model", nil,
				map[string]any{"200": responseRef("Stats")}),
		},
		prefix + "/indexer": map[string]any{
			"get": op("getIndexerStatus", "Indexer progress and skipped-history report", nil,
				map[string]any{"200": responseRef("IndexerStatus")}),
		},
	}
}

func openAPISchemas() map[string]any {
	str := func() map[string]any { return map[string]any{"type": "string"} }
	integer := func() map[string]any { return map[string]any{"type": "integer"} }
	return map[string]any{
		"Error": map[string]any{
			"type":       "object",
			"properties": map[string]any{"error": str()},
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
				"lag_ledgers":   integer(),
				"stale_seconds": nullable("integer", ""),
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
				"registered_at": integer(),
			},
		},
		"Institutions": arrayOf("Institution"),
		"InstitutionStats": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address":        str(),
				"grants_total":   integer(),
				"terms_released": integer(),
				"terms_refunded": integer(),
				"total_released": integer(),
				"dispute_rate":   map[string]any{"type": "number"},
			},
		},
		"Grant": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer(),
				"sponsor":       str(),
				"beneficiary":   str(),
				"institution":   str(),
				"token":         str(),
				"term_amount":   integer(),
				"terms_total":   integer(),
				"next_term":     integer(),
				"status":        str(),
				"created_at":    integer(),
				"locked_amount": integer(),
			},
		},
		"Grants": arrayOf("Grant"),
		"DueTerm": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer(),
				"term_index":    integer(),
				"release_after": integer(),
				"institution":   str(),
				"term_amount":   integer(),
				"token":         str(),
			},
		},
		"DueTerms": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"items": arrayOf("DueTerm"),
				"as_of": integer(),
			},
		},
		"Term": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"grant_id":      integer(),
				"term_index":    integer(),
				"status":        str(),
				"attested_at":   integer(),
				"release_after": integer(),
			},
		},
		"Terms": arrayOf("Term"),
		"Activity": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ledger":   integer(),
				"tx_hash":  str(),
				"contract": str(),
				"event":    str(),
				"payload":  map[string]any{},
				"seen_at":  map[string]any{"type": "string", "format": "date-time"},
			},
		},
		"ActivityList": arrayOf("Activity"),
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
				"cursor_ledger":          integer(),
				"chain_tip":              integer(),
				"lag_ledgers":            integer(),
				"updated_at":             nullable("string", "date-time"),
				"stale_seconds":          nullable("integer", ""),
				"last_gap_from":          nullable("integer", ""),
				"last_gap_to":            nullable("integer", ""),
				"last_gap_at":            nullable("string", "date-time"),
				"last_reconcile_at":      nullable("string", "date-time"),
				"last_reconcile_repairs": nullable("integer", ""),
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

func pathParam(name, desc string) map[string]any {
	return map[string]any{
		"name":        name,
		"in":          "path",
		"required":    true,
		"description": desc,
		"schema":      map[string]any{"type": "string"},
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
	m := map[string]any{"type": []any{t, "null"}}
	if format != "" {
		m["format"] = format
	}
	return m
}

// openapi serves the OpenAPI 3.1 document at GET /openapi.json.
func (s *Server) openapi(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, openAPISpec())
}
