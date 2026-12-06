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

// TestDragDropKeyboardValidationAndStays verifies WarpUI-grade primitives in real Chrome:
// real CDP pointer drag, Meta+K shortcut, HTML5 validation, and stays() stability assertion.
func TestDragDropKeyboardValidationAndStays(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/board", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>WarpUI Probe</title></head><body style="margin:0;padding:24px;font-family:sans-serif">
			<h1>Scheduler &amp; Validation Probe</h1>
			<div id="track" style="position:relative;width:600px;height:80px;border:1px solid #94a3b8;margin-bottom:16px">
				<div id="bar" style="position:absolute;left:40px;top:20px;width:120px;height:40px;background:#0ea5e9;color:#fff;line-height:40px;text-align:center;cursor:grab">Task A</div>
			</div>
			<div id="pos">left:40</div>
			<div id="palette" style="display:none;padding:8px;border:1px solid #333">Command Palette Open</div>
			<form id="f" onsubmit="return false">
				<label for="email">Email</label>
				<input id="email" type="email" required />
				<button type="submit">Validate</button>
			</form>
			<script>
				const bar = document.getElementById('bar');
				const pos = document.getElementById('pos');
				let dragging = false, startX = 0, origLeft = 40;
				bar.addEventListener('mousedown', (e) => { dragging = true; startX = e.clientX; origLeft = parseInt(bar.style.left, 10); });
				window.addEventListener('mousemove', (e) => {
					if (!dragging) return;
					const next = Math.max(0, origLeft + (e.clientX - startX));
					bar.style.left = next + 'px';
					pos.textContent = 'left:' + Math.round(next);
				});
				window.addEventListener('mouseup', () => { dragging = false; });
				window.addEventListener('keydown', (e) => {
					if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
						e.preventDefault();
						document.getElementById('palette').style.display = 'block';
					}
					if (e.key === 'Escape') {
						document.getElementById('palette').style.display = 'none';
					}
				});
			</script>
		</body></html>`)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	rep := Flow(t, srv.URL+"/board").
		Named("warpui-primitives").
		// 1. Real CDP mouse drag (+160px right)
		DragBy("#bar", 160, 0).
		AssertText("left:200").
		Stays(`parseInt(document.getElementById('bar').style.left, 10) === 200`, 300).
		// 2. Real CDP Meta+K shortcut & Escape close
		Press("Meta+K").
		WaitText("Command Palette Open").
		Press("Escape").
		AssertEval(`document.getElementById('palette').style.display === 'none'`).
		// 3. HTML5 validation check (empty -> invalid, bad email -> invalid, valid email -> valid)
		AssertInvalid("Email").
		Fill("Email", "not-an-email").
		AssertInvalid("Email").
		Fill("Email", "ok@example.com").
		AssertValid("Email").
		Snap("verified").
		Run()

	if rep.Summary.Pass != 1 {
		t.Fatalf("expected PASS, got %+v", rep.Summary)
	}
	t.Logf("WarpUI-grade D&D + Meta+K + stays + validation completed in %dms", rep.TotalDurationMs)
}
