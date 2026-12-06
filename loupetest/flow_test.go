package loupetest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestFullCRUDFormFlow verifies creating, listing, editing, updating, and deleting a record
// end-to-end in a real headless Chrome browser using label/text locators.
func TestFullCRUDFormFlow(t *testing.T) {
	type order struct {
		ID     int
		Number string
		Status string
		Amount string
		Rush   bool
	}
	var (
		mu     sync.Mutex
		nextID = 1
		orders = map[int]*order{}
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/admin/orders", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			o := &order{
				ID:     nextID,
				Number: r.FormValue("order_number"),
				Status: r.FormValue("status"),
				Amount: r.FormValue("amount"),
				Rush:   r.FormValue("rush") == "on",
			}
			orders[nextID] = o
			nextID++
			http.Redirect(w, r, "/admin/orders", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var rows strings.Builder
		for _, o := range orders {
			rows.WriteString(fmt.Sprintf(
				`<tr><td>%s</td><td>%s</td><td>$%s</td><td>%t</td><td><a href="/admin/orders/%d/edit">Edit %s</a></td></tr>`,
				o.Number, o.Status, o.Amount, o.Rush, o.ID, o.Number,
			))
		}
		fmt.Fprintf(w, `<!doctype html><html><head><title>Orders</title></head><body>
			<h1>Orders</h1>
			<p>Manage customer orders.</p>
			<a href="/admin/orders/create">New Order</a>
			<table><tbody>%s</tbody></table>
		</body></html>`, rows.String())
	})

	mux.HandleFunc("/admin/orders/create", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Create Order</title></head><body>
			<h1>Create Order</h1>
			<form method="POST" action="/admin/orders">
				<label for="order_number">Order Number *</label>
				<input id="order_number" name="order_number" type="text" required />
				<label for="status">Status</label>
				<select id="status" name="status">
					<option value="pending">Pending</option>
					<option value="processing">Processing</option>
					<option value="completed">Completed</option>
				</select>
				<label for="amount">Amount (USD)</label>
				<input id="amount" name="amount" type="number" />
				<label><input type="checkbox" name="rush" /> Rush Delivery</label>
				<button type="submit">Create Order</button>
			</form>
		</body></html>`)
	})

	mux.HandleFunc("/admin/orders/", func(w http.ResponseWriter, r *http.Request) {
		tail := strings.TrimPrefix(r.URL.Path, "/admin/orders/")
		parts := strings.Split(tail, "/")
		id, _ := strconv.Atoi(parts[0])

		mu.Lock()
		defer mu.Unlock()
		o := orders[id]
		if o == nil {
			http.NotFound(w, r)
			return
		}
		if len(parts) == 2 && parts[1] == "delete" && r.Method == http.MethodPost {
			delete(orders, id)
			http.Redirect(w, r, "/admin/orders", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			o.Amount = r.FormValue("amount")
			o.Status = r.FormValue("status")
			http.Redirect(w, r, fmt.Sprintf("/admin/orders/%d/edit", id), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		sel := func(v string) string {
			if o.Status == v {
				return "selected"
			}
			return ""
		}
		fmt.Fprintf(w, `<!doctype html><html><head><title>Edit Order</title></head><body>
			<h1>Edit %s</h1>
			<form method="POST" action="/admin/orders/%d">
				<label for="status">Status</label>
				<select id="status" name="status">
					<option value="pending" %s>Pending</option>
					<option value="processing" %s>Processing</option>
					<option value="completed" %s>Completed</option>
				</select>
				<label for="amount">Amount (USD)</label>
				<input id="amount" name="amount" type="number" value="%s" />
				<button type="submit">Save Changes</button>
			</form>
			<form method="POST" action="/admin/orders/%d/delete">
				<button type="submit">Delete Order</button>
			</form>
		</body></html>`, o.Number, o.ID, sel("pending"), sel("processing"), sel("completed"), o.Amount, o.ID)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rep := Flow(t, srv.URL+"/admin/orders").
		Named("orders-full-crud").
		Click("New Order").
		AssertURL("/admin/orders/create").
		Fill("Order Number", "ORD-2026-88").
		Select("Status", "Processing").
		Fill("Amount (USD)", "1500").
		Check("Rush Delivery").
		Click("Create Order").
		AssertURL("/admin/orders").
		AssertText("ORD-2026-88").
		AssertText("$1500").
		Snap("after-create").
		Click("Edit ORD-2026-88").
		AssertValue("Amount (USD)", "1500").
		Select("Status", "Completed").
		Fill("Amount (USD)", "2990").
		Click("Save Changes").
		AssertValue("Amount (USD)", "2990").
		Snap("after-update").
		Click("Delete Order").
		AssertURL("/admin/orders").
		AssertNoText("ORD-2026-88").
		Snap("after-delete").
		Run()

	if rep.Summary.Pass != 1 {
		t.Fatalf("expected PASS, got %+v", rep.Summary)
	}
	t.Logf("Full Create -> List -> Edit -> Update -> Persist Check -> Delete (22 steps) completed in %dms", rep.TotalDurationMs)
}
