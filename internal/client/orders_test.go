package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func transactionJSON(id, status, product, location string) string {
	return fmt.Sprintf(`{"transaction":{"id":%q,"status":%q,"server_number":null,"product":{"id":%q,"location":%q}}}`,
		id, status, product, location)
}

// orderAPI answers the standard order endpoints, see kindOrderAPI.
func orderAPI(t *testing.T, existing, placed []string, answer http.HandlerFunc) http.HandlerFunc {
	return kindOrderAPI(t, StandardOrder, existing, placed, answer)
}

// kindOrderAPI answers the order endpoints of a kind: the order list holds existing orders,
// and the order itself adds placed ones to the list and then answers with answer.
func kindOrderAPI(t *testing.T, kind OrderKind, existing, placed []string, answer http.HandlerFunc) http.HandlerFunc {
	var mu sync.Mutex
	orders := existing
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /key":
			respond(http.StatusOK, `[]`)(w, r)
		case "GET " + kind.transactions():
			mu.Lock()
			list := strings.Join(orders, ",")
			mu.Unlock()
			if list == "" {
				respond(http.StatusNotFound, `{"error":{"status":404,"code":"NOT_FOUND","message":"No transactions found"}}`)(w, r)
				return
			}
			respond(http.StatusOK, "["+list+"]")(w, r)
		case "POST " + kind.transactions():
			mu.Lock()
			orders = append(orders, placed...)
			mu.Unlock()
			answer(w, r)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}
}

func TestOrderServerSendsTheOrder(t *testing.T) {
	var form string
	c := newTestClient(t, orderAPI(t, nil, nil, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		form = r.PostForm.Encode()
		respond(http.StatusCreated, transactionJSON("B1", "in process", "AX42-1", "FSN1"))(w, r)
	}))

	tx, err := c.OrderServer(t.Context(), &Order{
		ProductID: "AX42-1", Location: "FSN1", Addons: []string{"primary_ipv4"}, AuthorizedKeys: []string{"aa:bb"}, Test: true,
	})
	if err != nil || tx.ID != "B1" {
		t.Fatalf("OrderServer() = %+v, %v", tx, err)
	}
	if want := "addon%5B%5D=primary_ipv4&authorized_key%5B%5D=aa%3Abb&location=FSN1&product_id=AX42-1&test=true"; form != want {
		t.Errorf("form = %s, want %s", form, want)
	}
}

func TestOrderServerFindsAnOrderWithoutAnswer(t *testing.T) {
	old := transactionJSON("B1", "ready", "AX42-1", "FSN1")
	tests := []struct {
		name    string
		placed  []string
		wantID  string
		wantErr string
	}{
		{"placed", []string{transactionJSON("B2", "in process", "AX42-1", "FSN1")}, "B2", ""},
		{"not placed", nil, "", "no server was ordered"},
		{"other product", []string{transactionJSON("B2", "in process", "AX42-2", "FSN1")}, "", "no server was ordered"},
		{"other location", []string{transactionJSON("B2", "in process", "AX42-1", "HEL1")}, "", "no server was ordered"},
		{"other addons", []string{strings.Replace(transactionJSON("B2", "in process", "AX42-1", "FSN1"),
			`}}}`, `},"addons":["primary_ipv4"]}}`, 1)}, "", "no server was ordered"},
		{"other image", []string{strings.Replace(transactionJSON("B2", "in process", "AX42-1", "FSN1"),
			`"location":"FSN1"`, `"location":"FSN1","dist":"Debian 13 base"`, 1)}, "", "no server was ordered"},
		{"ambiguous", []string{
			transactionJSON("B2", "in process", "AX42-1", "FSN1"),
			transactionJSON("B3", "in process", "AX42-1", "FSN1"),
		}, "", "one of: B2, B3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, orderAPI(t, []string{old}, tt.placed, dropConnection))
			tx, err := c.OrderServer(t.Context(), &Order{ProductID: "AX42-1", Location: "FSN1"})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("OrderServer() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || tx.ID != tt.wantID {
				t.Errorf("OrderServer() = %+v, %v; want %s", tx, err, tt.wantID)
			}
		})
	}
}

func TestOrderServerFindsAnAuctionOrder(t *testing.T) {
	placed := []string{
		`{"transaction":{"id":"B2","status":"in process","product":{"id":2},"addons":[]}}`,
		`{"transaction":{"id":"B3","status":"in process","product":{"id":2345678},"addons":[]}}`,
	}
	c := newTestClient(t, kindOrderAPI(t, AuctionOrder, nil, placed, dropConnection))
	tx, err := c.OrderServer(t.Context(), &Order{Kind: AuctionOrder, ProductID: "2345678"})
	if err != nil || tx.ID != "B3" || tx.Product.ID != "2345678" {
		t.Errorf("OrderServer() = %+v, %v; want B3", tx, err)
	}
}

func TestOrderServerRejectedIsNotLookedUp(t *testing.T) {
	placed := []string{transactionJSON("B2", "in process", "AX42-1", "FSN1")} // looking it up would adopt it
	c := newTestClient(t, orderAPI(t, nil, placed, respond(http.StatusPreconditionFailed,
		`{"error":{"status":412,"code":"PRECONDITION_FAILED","message":"Order cannot be accepted"}}`)))
	if _, err := c.OrderServer(t.Context(), &Order{ProductID: "AX42-1"}); !hasStatus(err, http.StatusPreconditionFailed) {
		t.Errorf("OrderServer() error = %v, want the 412", err)
	}
}

func TestOrdersAreSentOneAtATime(t *testing.T) {
	var inFlight atomic.Int32
	c := newTestClient(t, orderAPI(t, nil, nil, func(w http.ResponseWriter, r *http.Request) {
		if inFlight.Add(1) > 1 {
			t.Error("orders overlap")
		}
		defer inFlight.Add(-1)
		slow(respond(http.StatusCreated, transactionJSON("B1", "in process", "AX42-1", "FSN1")))(w, r)
	}))

	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := c.OrderServer(t.Context(), &Order{ProductID: "AX42-1"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestWaitServerOrder(t *testing.T) {
	var reads atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/server":
			respond(http.StatusOK, fmt.Sprintf(`[{"server":{"server_number":%d}}]`, reads.Load()))(w, r)
		case "/order/server/transaction/B 1":
			status := "in process"
			if reads.Add(1) == 3 {
				status = "ready"
			}
			respond(http.StatusOK, `{"transaction":{"id":"B 1","status":"`+status+`","server_number":7}}`)(w, r)
		default: // proving the credentials before the first order request
			respond(http.StatusOK, `[]`)(w, r)
		}
	})
	c.pollInterval = time.Millisecond

	if _, err := c.Servers(t.Context()); err != nil { // cached before the server is delivered
		t.Fatal(err)
	}
	tx, err := c.WaitServerOrder(t.Context(), StandardOrder, "B 1")
	if err != nil || tx.Status != TransactionReady || *tx.ServerNumber != 7 {
		t.Fatalf("WaitServerOrder() = %+v, %v", tx, err)
	}
	if s, err := c.Server(t.Context(), 3); s == nil || err != nil {
		t.Errorf("Server(3) after delivery = %v, %v; want the server from a fresh list", s, err)
	}
}

func TestWaitServerOrderStopsWithTheContext(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		respond(http.StatusOK, `{"transaction":{"id":"B1","status":"in process"}}`)(w, r)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	c.pollInterval = time.Millisecond
	if _, err := c.WaitServerOrder(ctx, StandardOrder, "B1"); ctx.Err() == nil || err == nil {
		t.Errorf("WaitServerOrder() error = %v, want one after the timeout", err)
	}
}
