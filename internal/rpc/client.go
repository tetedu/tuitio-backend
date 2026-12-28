// Package rpc is a minimal Soroban RPC client covering exactly the calls the
// indexer needs: getEvents and getLatestLedger.
package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tetedu/tuitio-backend/internal/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/tetedu/tuitio-backend/internal/telemetry"
)

type Client struct {
	url           string
	http          *http.Client
	credentialsMu sync.RWMutex
	credentials   []string
}

func New(url string) *Client {
	return &Client{
		url:  url,
		http: &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *Client) SetHTTPClient(client *http.Client) {
	c.http = client
}

func (c *Client) SetCredentials(credentials []string) {
	c.credentialsMu.Lock()
	c.credentials = append([]string(nil), credentials...)
	c.credentialsMu.Unlock()
}

func (c *Client) credential() string {
	c.credentialsMu.RLock()
	defer c.credentialsMu.RUnlock()
	if len(c.credentials) == 0 {
		return ""
	}
	return c.credentials[0]
}

type rpcRequest struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      int       `json:"id"`
	Method  string    `json:"method"`
	Params  rpcParams `json:"params"`
}

type rpcParams struct {
	StartLedger uint32        `json:"startLedger"`
	Filters     []EventFilter `json:"filters,omitempty"`
	Limit       uint32        `json:"limit,omitempty"`
}

type EventFilter struct {
	Type        string   `json:"type"`
	ContractIDs []string `json:"contractIds,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// RangeError reports that the requested startLedger fell outside the window
// of history the RPC still retains. The indexer recovers by skipping its
// cursor forward to Oldest, which loses the events in between.
type RangeError struct {
	Oldest uint32
	Newest uint32
	msg    string
}

func (e *RangeError) Error() string { return e.msg }

// rangeRe matches the retention window the RPC reports, e.g.
// "startLedger must be within the ledger range: 4674323 - 4795282".
var rangeRe = regexp.MustCompile(`ledger range:\s*(\d+)\s*-\s*(\d+)`)

// asRangeError converts an RPC error into a RangeError when it reports a
// retention window, so callers can recover instead of retrying forever.
func asRangeError(e *rpcError) error {
	m := rangeRe.FindStringSubmatch(e.Message)
	if m == nil {
		return e
	}
	oldest, err1 := strconv.ParseUint(m[1], 10, 32)
	newest, err2 := strconv.ParseUint(m[2], 10, 32)
	if err1 != nil || err2 != nil {
		return e
	}
	return &RangeError{
		Oldest: uint32(oldest),
		Newest: uint32(newest),
		msg:    e.Error(),
	}
}

// Event is one contract event as returned by getEvents.
type Event struct {
	ID             string   `json:"id"`
	Type           string   `json:"type"`
	Ledger         uint32   `json:"ledger"`
	LedgerClosedAt string   `json:"ledgerClosedAt"`
	ContractID     string   `json:"contractId"`
	Topic          []string `json:"topic"`
	Value          string   `json:"value"`
	TxHash         string   `json:"txHash"`
}

type getEventsResult struct {
	Events       []Event `json:"events"`
	LatestLedger uint32  `json:"latestLedger"`
	Cursor       string  `json:"cursor"`
}

type getLatestLedgerResult struct {
	ID string `json:"id"`
	// Some RPC builds report the tip as "latestLedger", others as "sequence".
	LatestLedger uint32 `json:"latestLedger"`
	Sequence     uint32 `json:"sequence"`
}

func (c *Client) call(ctx context.Context, method string, params rpcParams, out any) (err error) {
	ctx, span := otel.Tracer.Start(ctx, "rpc."+method)
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()
	span.SetAttributes(attribute.String("rpc.method", method))

	body, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: 1, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if credential := c.credential(); credential != "" {
		if strings.HasPrefix(strings.ToLower(credential), "bearer ") ||
			strings.HasPrefix(strings.ToLower(credential), "basic ") {
			req.Header.Set("Authorization", credential)
		} else {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("post %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()

	var parsed rpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return fmt.Errorf("decode %s response: %w", method, err)
	}
	if parsed.Error != nil {
		return asRangeError(parsed.Error)
	}
	if err := json.Unmarshal(parsed.Result, out); err != nil {
		return fmt.Errorf("unmarshal %s result: %w", method, err)
	}
	return nil
}

// LatestLedger returns the current chain tip.
func (c *Client) LatestLedger(ctx context.Context) (uint32, error) {
	ctx, span := telemetry.Tracer("rpc").Start(ctx, "rpc.LatestLedger")
	defer span.End()
	var res getLatestLedgerResult
	if err := c.call(ctx, "getLatestLedger", rpcParams{}, &res); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return 0, err
	}
	if res.LatestLedger != 0 {
		span.SetAttributes(attribute.Int("rpc.ledger", int(res.LatestLedger)))
		return res.LatestLedger, nil
	}
	span.SetAttributes(attribute.Int("rpc.ledger", int(res.Sequence)))
	return res.Sequence, nil
}

// Ping reports whether the Soroban RPC endpoint is reachable and answering
// JSON-RPC calls, independent of whether the database behind the API is up.
// It reuses getLatestLedger — the cheapest call the client already makes —
// rather than adding a second RPC method just to probe liveness.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.LatestLedger(ctx)
	return err
}

// Events returns contract events for the two Tuitio contracts starting at
// startLedger. The RPC caps the ledger span per request, so callers page by
// advancing startLedger past the highest ledger seen. An optional limit
// overrides the default batch size of 100.
func (c *Client) Events(ctx context.Context, startLedger uint32, contracts []string, limit ...uint32) ([]Event, uint32, error) {
	ctx, span := telemetry.Tracer("rpc").Start(ctx, "rpc.Events")
	defer span.End()
	span.SetAttributes(attribute.Int("rpc.start_ledger", int(startLedger)))
	var res getEventsResult
	batchSize := uint32(100)
	if len(limit) > 0 && limit[0] > 0 {
		batchSize = limit[0]
	}
	params := rpcParams{
		StartLedger: startLedger,
		Filters:     []EventFilter{{Type: "contract", ContractIDs: contracts}},
		Limit:       batchSize,
	}
	if err := c.call(ctx, "getEvents", params, &res); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, 0, err
	}
	span.SetAttributes(
		attribute.Int("rpc.events_returned", len(res.Events)),
		attribute.Int("rpc.latest_ledger", int(res.LatestLedger)),
	)
	return res.Events, res.LatestLedger, nil
}

type getNetworkResult struct {
	FriendbotURL    string `json:"friendbotUrl"`
	Passphrase      string `json:"passphrase"`
	ProtocolVersion uint32 `json:"protocolVersion"`
}

// Network returns the network passphrase reported by the RPC node.
func (c *Client) Network(ctx context.Context) (string, error) {
	var res getNetworkResult
	if err := c.call(ctx, "getNetwork", rpcParams{}, &res); err != nil {
		return "", err
	}
	return res.Passphrase, nil
}

// contractRe matches a valid Stellar contract address: starts with C, 56 base-32 chars total.
var contractRe = regexp.MustCompile(`^C[A-Z2-7]{55}$`)

// CheckNetworkAndContracts logs the RPC network passphrase, warns if it does
// not match expectedPassphrase (when non-empty), and validates that every
// address in contracts looks like a contract address.
func (c *Client) CheckNetworkAndContracts(ctx context.Context, expectedPassphrase string, contracts []string) error {
	passphrase, err := c.Network(ctx)
	if err != nil {
		slog.Default().Warn("could not read network passphrase from RPC", "error", err)
	} else {
		slog.Default().Info("soroban network", "passphrase", passphrase)
		if expectedPassphrase != "" && passphrase != expectedPassphrase {
			slog.Default().Warn("network passphrase mismatch",
				"expected", expectedPassphrase,
				"got", passphrase)
		}
	}
	for _, addr := range contracts {
		if !contractRe.MatchString(addr) {
			slog.Default().Warn("contract address does not look like a Stellar contract ID",
				"address", addr)
		}
	}
	return nil
}
