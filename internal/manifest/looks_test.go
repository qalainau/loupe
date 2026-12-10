package manifest

import (
	"encoding/json"
	"reflect"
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

func TestMergeLooksMergesSectionsFieldByField(t *testing.T) {
	defaults := &Looks{Contrast: &LooksContrast{Exclude: []string{".x"}, Min: 2.5}, Modals: &LooksModals{Param: "action"}, SPA: &LooksSPA{Detect: "a", Navigate: "b({url})"}}
	got := MergeLooks(defaults, &Looks{Contrast: &LooksContrast{Min: 4}, Modals: &LooksModals{Scope: ".m"}})
	if got.Contrast.Min != 4 || len(got.Contrast.Exclude) != 1 || got.Modals.Scope != ".m" || got.Modals.Param != "action" || got.SPA.Detect != "a" {
		t.Fatalf("%+v %+v %+v", got.Contrast, got.Modals, got.SPA)
	}
}

// Every field of Looks set on either side must survive MergeLooks. text_selectors was once dropped, so a config's
// explanatory-text selectors never reached the cjk-space check.
func TestMergeLooksKeepsEveryField(t *testing.T) {
	filled := func() *Looks {
		var l Looks
		v := reflect.ValueOf(&l).Elem()
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if !f.CanSet() {
				continue
			}
			switch f.Kind() {
			case reflect.String:
				f.SetString("x")
			case reflect.Ptr:
				f.Set(reflect.New(f.Type().Elem()))
			case reflect.Slice:
				f.Set(reflect.MakeSlice(f.Type(), 1, 1))
			case reflect.Map:
				m := reflect.MakeMap(f.Type())
				m.SetMapIndex(reflect.New(f.Type().Key()).Elem(), reflect.New(f.Type().Elem()).Elem())
				f.Set(m)
			default:
				t.Fatalf("field %s: kind %s not covered by this test", v.Type().Field(i).Name, f.Kind())
			}
		}
		return &l
	}
	for _, side := range []string{"defaults", "override"} {
		var got *Looks
		if side == "defaults" {
			got = MergeLooks(filled(), nil)
		} else {
			got = MergeLooks(nil, filled())
		}
		v := reflect.ValueOf(got).Elem()
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() && v.Field(i).IsZero() {
				t.Errorf("MergeLooks drops %s when only the %s set it", v.Type().Field(i).Name, side)
			}
		}
	}
}
