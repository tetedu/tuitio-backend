package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go/xdr"
	"github.com/tetedu/tuitio-backend/internal/rpc"
	"github.com/tetedu/tuitio-backend/internal/store"
)

func TestDevstackIndexesRPCEventAndServesReadModel(t *testing.T) {
	const eventLedger = uint32(101)
	registrationEvent := institutionRegistrationEvent(t)
	fixtureEvent := rpc.Event{
		ID:             "devstack-e2e-grant-created",
		Type:           "contract",
		Ledger:         eventLedger,
		LedgerClosedAt: "2026-01-02T03:04:05Z",
		ContractID:     "CESCROW",
		Topic:          grantCreatedTopics,
		Value:          grantCreatedValue,
		TxHash:         "devstack-e2e-tx",
	}

	rpcServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string `json:"method"`
			Params struct {
				StartLedger uint32 `json:"startLedger"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode RPC request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var events []rpc.Event
		if request.Method == "getEvents" && request.Params.StartLedger <= eventLedger {
			events = []rpc.Event{registrationEvent, fixtureEvent}
		}
		result := map[string]any{"events": events, "latestLedger": eventLedger}
		if err := json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": result,
		}); err != nil {
			t.Errorf("encode RPC response: %v", err)
		}
	}))
	defer rpcServer.Close()

	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test source path")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	// Windows will not exec a file without the .exe suffix, and `go build -o`
	// writes exactly the name it is given.
	binaryName := "devstack"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	binary := filepath.Join(t.TempDir(), binaryName)
	buildCtx, buildCancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer buildCancel()
	build := exec.CommandContext(buildCtx, "go", "build", "-o", binary, "./cmd/devstack")
	build.Dir = repoRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/devstack: %v\n%s", err, output)
	}

	ports := unusedTCPPorts(t, 2)
	apiPort, postgresPort := ports[0], ports[1]
	runCtx, runCancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer runCancel()
	cmd := exec.CommandContext(runCtx, binary)
	cmd.Dir = t.TempDir()
	cmd.Env = withEnvironment(os.Environ(), map[string]string{
		"HOST":                   "127.0.0.1",
		"PORT":                   strconv.Itoa(int(apiPort)),
		"DEVSTACK_POSTGRES_PORT": strconv.Itoa(int(postgresPort)),
		"SOROBAN_RPC_URL":        rpcServer.URL,
		"REGISTRY_CONTRACT":      "CREGISTRY",
		"ESCROW_CONTRACT":        "CESCROW",
		"START_LEDGER":           "99",
	})
	var output bytes.Buffer
	logs := &synchronizedBuffer{buffer: &output}
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start cmd/devstack: %v", err)
	}
	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait() }()
	processExited := false
	defer func() {
		if processExited {
			return
		}
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-processDone:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-processDone
		}
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/grants/0", apiPort)
	var grant store.Grant
	for {
		select {
		case err := <-processDone:
			processExited = true
			t.Fatalf("cmd/devstack exited before serving the indexed grant: %v\n%s", err, logs.String())
		case <-runCtx.Done():
			t.Fatalf("timed out waiting for indexed grant: %v\n%s", runCtx.Err(), logs.String())
		default:
		}

		request, err := http.NewRequestWithContext(runCtx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatalf("build API request: %v", err)
		}
		response, err := client.Do(request)
		if err == nil {
			if response.StatusCode == http.StatusOK {
				err = json.NewDecoder(response.Body).Decode(&grant)
				_ = response.Body.Close()
				if err != nil {
					t.Fatalf("decode API grant: %v", err)
				}
				break
			}
			_ = response.Body.Close()
		}
		select {
		case <-runCtx.Done():
			t.Fatalf("timed out waiting for indexed grant: %v\n%s", runCtx.Err(), logs.String())
		case <-time.After(200 * time.Millisecond):
		}
	}

	if grant.GrantID != 0 ||
		grant.Sponsor != "GBDC3OQELLUAAZURNZ5ROOP34LQRBRTV3ZQZK7EUZTM2DYVALBS6P3JI" ||
		grant.Beneficiary != "GASR6NC63LZVXH6UND2HAUVGIJPXYC7ZTTG453ACJDXD3CXU37GYTMA4" ||
		grant.Institution != "GBSHG7BPNWLUQFM26QXI3ZDCOFPG5SSG4THHQRCAXQSPLTDBT7DEQ7XO" ||
		grant.TermAmount != 500000000 || grant.TermsTotal != 3 {
		t.Fatalf("API grant does not match the indexed event: %+v", grant)
	}
	wantCreatedAt, err := time.Parse(time.RFC3339, fixtureEvent.LedgerClosedAt)
	if err != nil {
		t.Fatalf("parse fixture timestamp: %v", err)
	}
	if grant.CreatedAt != wantCreatedAt.Unix() {
		t.Errorf("created_at = %d, want %d", grant.CreatedAt, wantCreatedAt.Unix())
	}
	if grant.LockedAmount != 1500000000 {
		t.Errorf("locked_amount = %d, want 1500000000", grant.LockedAmount)
	}
}

func institutionRegistrationEvent(t *testing.T) rpc.Event {
	t.Helper()
	const institution = "GBSHG7BPNWLUQFM26QXI3ZDCOFPG5SSG4THHQRCAXQSPLTDBT7DEQ7XO"

	address := func(value string) xdr.ScVal {
		account, err := xdr.AddressToAccountId(value)
		if err != nil {
			t.Fatalf("parse account address %s: %v", value, err)
		}
		scAddress, err := xdr.NewScAddress(xdr.ScAddressTypeScAddressTypeAccount, account)
		if err != nil {
			t.Fatalf("build XDR address: %v", err)
		}
		result, err := xdr.NewScVal(xdr.ScValTypeScvAddress, scAddress)
		if err != nil {
			t.Fatalf("build XDR address value: %v", err)
		}
		return result
	}
	symbol := func(value string) xdr.ScVal {
		result, err := xdr.NewScVal(xdr.ScValTypeScvSymbol, xdr.ScSymbol(value))
		if err != nil {
			t.Fatalf("build XDR symbol %s: %v", value, err)
		}
		return result
	}
	stringValue := func(value string) xdr.ScVal {
		result, err := xdr.NewScVal(xdr.ScValTypeScvString, xdr.ScString(value))
		if err != nil {
			t.Fatalf("build XDR string: %v", err)
		}
		return result
	}
	registeredAt, err := xdr.NewScVal(xdr.ScValTypeScvU64, xdr.Uint64(1700000000))
	if err != nil {
		t.Fatalf("build registered_at XDR value: %v", err)
	}
	fields := xdr.ScMap{
		{Key: symbol("payout"), Val: address(institution)},
		{Key: symbol("name"), Val: stringValue("Test Institution")},
		{Key: symbol("country"), Val: stringValue("RW")},
		{Key: symbol("registered_at"), Val: registeredAt},
	}
	value, err := xdr.NewScVal(xdr.ScValTypeScvMap, &fields)
	if err != nil {
		t.Fatalf("build registration event XDR map: %v", err)
	}
	valueXDR, err := xdr.MarshalBase64(value)
	if err != nil {
		t.Fatalf("marshal registration event XDR: %v", err)
	}
	nameXDR, err := xdr.MarshalBase64(symbol(EventInstitutionRegistered))
	if err != nil {
		t.Fatalf("marshal registration topic: %v", err)
	}
	institutionXDR, err := xdr.MarshalBase64(address(institution))
	if err != nil {
		t.Fatalf("marshal institution topic: %v", err)
	}
	return rpc.Event{
		ID:             "devstack-e2e-institution-registered",
		Type:           "contract",
		Ledger:         100,
		LedgerClosedAt: "2026-01-02T03:04:05Z",
		ContractID:     "CREGISTRY",
		Topic:          []string{nameXDR, institutionXDR},
		Value:          valueXDR,
		TxHash:         "devstack-e2e-registration-tx",
	}
}

func unusedTCPPorts(t *testing.T, count int) []uint32 {
	t.Helper()
	listeners := make([]net.Listener, 0, count)
	defer func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()
	ports := make([]uint32, 0, count)
	for range count {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve TCP port: %v", err)
		}
		listeners = append(listeners, listener)
		_, portText, err := net.SplitHostPort(listener.Addr().String())
		if err != nil {
			t.Fatalf("read reserved TCP port: %v", err)
		}
		port, err := strconv.ParseUint(portText, 10, 16)
		if err != nil {
			t.Fatalf("parse reserved TCP port: %v", err)
		}
		ports = append(ports, uint32(port))
	}
	return ports
}

func withEnvironment(environment []string, values map[string]string) []string {
	out := make([]string, 0, len(environment)+len(values))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if _, replace := values[key]; !replace {
			out = append(out, entry)
		}
	}
	for key, value := range values {
		out = append(out, key+"="+value)
	}
	return out
}

type synchronizedBuffer struct {
	mu     sync.Mutex
	buffer *bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}
