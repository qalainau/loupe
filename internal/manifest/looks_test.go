package manifest

import (
	"encoding/json"
	"testing"
)

func TestManifestLooksDefaultsDecodeAndMerge(t *testing.T) {
	var m Manifest
	raw := `{"version":"1","locales":["en","ja"],"routes":[{"name":"a","path":"/a"}],"looks":{"locale_param":"lang","dark_class":"dark","contrast":{"exclude":[".x"]},"modals":{"param":"action"}}}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m.Looks == nil || m.Looks.LocaleParam != "lang" || m.Looks.Contrast == nil || m.Looks.Modals == nil {
		t.Fatalf("%+v", m.Looks)
	}
	on := true
	got := MergeLooks(m.Looks, &Looks{Enabled: &on, LocaleParam: "l", Allow: []LooksAllow{{Check: "clipped", Reason: "r"}}})
	if got.LocaleParam != "l" || got.DarkClass != "dark" || got.Enabled == nil || len(got.Allow) != 1 || got.Contrast == nil {
		t.Fatalf("override wins field by field: %+v", got)
	}
	if MergeLooks(nil, nil) != nil {
		t.Fatal("no looks anywhere stays nil")
	}
}
