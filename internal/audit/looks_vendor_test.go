package audit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestVendorSourcePlaceholdersMatchWholeText(t *testing.T) {
	src, ok := vendorSource(":label 作成")
	if !ok {
		t.Fatal("string with a space is kept")
	}
	for text, want := range map[string]bool{
		"会議室 作成":      true,
		"会議 室 作成":     true,  // a placeholder matches any text
		"  会議室\n 作成 ": true,  // whitespace is normalised
		"会議室 作成 済み":   false, // the whole text must match, not a part
		"作成":          false,
	} {
		if got := vendorTextMatches([]string{src}, text); got != want {
			t.Errorf("%q: got %v want %v (%s)", text, got, want, src)
		}
	}
	if _, ok := vendorSource("作成"); ok {
		t.Error("a string without a space cannot hold a CJK space")
	}
	if src, _ := vendorSource("削除 (:count)件"); !vendorTextMatches([]string{src}, "削除 (3)件") || vendorTextMatches([]string{src}, "削除 3件") {
		t.Errorf("regex characters are literal: %s", src)
	}
	if src, _ := vendorSource(`拖放文件，或者 <span class="x">浏览</span>`); !vendorTextMatches([]string{src}, "拖放文件，或者 浏览") {
		t.Errorf("tags are replaced by a space and collapsed: %s", src)
	}
}

func TestVendorSourcesAreScopedToTheLocale(t *testing.T) {
	p := &looksPlan{cfg: manifest.Looks{VendorTexts: map[string][]string{"ja": {":label 作成"}, "zh-TW": {"建立 :label"}}}}
	if got := p.vendorSources("ja"); len(got) != 1 {
		t.Fatalf("ja: %v", got)
	}
	if got := p.vendorSources("zh_TW"); len(got) != 1 {
		t.Fatalf("zh_TW matches zh-TW: %v", got)
	}
	if got := p.vendorSources("zh_CN"); len(got) != 0 {
		t.Fatalf("zh_CN has none: %v", got)
	}
	if (*looksPlan)(nil).vendorSources("ja") != nil {
		t.Fatal("nil plan")
	}
}

func TestMergeLooksJoinsVendorTextsPerLocale(t *testing.T) {
	m := manifest.MergeLooks(
		&manifest.Looks{VendorTexts: map[string][]string{"ja": {"a b"}}},
		&manifest.Looks{VendorTexts: map[string][]string{"ja": {"c d"}, "zh_CN": {"e f"}}},
	)
	if len(m.VendorTexts["ja"]) != 2 || len(m.VendorTexts["zh_CN"]) != 1 {
		t.Fatalf("%v", m.VendorTexts)
	}
}

func TestVendorTextsDropCjkSpaceThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="ja"><head><title>v</title></head><body><h1>ベンダー文言のページです</h1>
<h2>会議室 作成</h2><p>日本 語のテキストです。</p><p>Filler paragraph so the document has enough visible text content.</p></body></html>`)
	}))
	defer srv.Close()
	run := func(vendor map[string][]string) map[string]int {
		rep := runLooksPages(t, Options{
			BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "v", Path: "/"}},
			Looks: &manifest.Looks{Locales: []string{"ja"}, LocaleParam: "lang", Checks: []string{"cjk-space"}, Baseline: t.TempDir() + "/none.json", VendorTexts: vendor},
		})
		n := map[string]int{}
		for _, s := range rep.Shots {
			if s.Spec.Name == "v-ja" {
				for _, f := range s.Looks {
					n[f.Kind]++
				}
			}
		}
		return n
	}
	if n := run(nil); n["h2."] != 1 || n["p."] != 1 {
		t.Fatalf("without vendor texts both are reported: %v", n)
	}
	if n := run(map[string][]string{"ja": {":label 作成"}}); n["h2."] != 0 || n["p."] != 1 {
		t.Fatalf("only the framework text is dropped: %v", n)
	}
	if n := run(map[string][]string{"zh_CN": {":label 作成"}}); n["h2."] != 1 {
		t.Fatalf("another locale's list does not apply: %v", n)
	}
}
