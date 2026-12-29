package analytics

import (
	"reflect"
	"testing"

	"github.com/emerson/emerbot/packages/domain"
)

// An amount that slips back to a bare int64 goes out in centavos beside
// neighbours in reais — 100 times too large, and nothing else would notice. In
// these payloads int64 has no other use: counts and percentages are int.
func TestEveryInt64InThePayloadsIsMoney(t *testing.T) {
	money := reflect.TypeFor[domain.Money]()
	seen := map[reflect.Type]bool{}
	amounts := 0
	var walk func(path string, typ reflect.Type)
	walk = func(path string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(path, typ.Elem())
		case reflect.Int64:
			amounts++
			if typ != money {
				t.Errorf("%s is %s, want domain.Money", path, typ)
			}
		case reflect.Struct:
			if seen[typ] || typ.PkgPath() != reflect.TypeFor[Analysis]().PkgPath() {
				return
			}
			seen[typ] = true
			for f := range typ.Fields() {
				if f.IsExported() && f.Tag.Get("json") != "-" {
					walk(path+"."+f.Name, f.Type)
				}
			}
		}
	}
	walk("Analysis", reflect.TypeFor[Analysis]())
	walk("ProjectionExperiment", reflect.TypeFor[ProjectionExperiment]())
	if amounts < 40 {
		t.Fatalf("walked only %d amounts; the walk is broken", amounts)
	}
}
