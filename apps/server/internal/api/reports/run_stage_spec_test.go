package reports

import (
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestRunStageEnumMatchesOpenAPI(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller")
	}
	serverDir := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filename))))
	loader := &openapi3.Loader{Context: t.Context()}
	doc, err := loader.LoadFromFile(filepath.Join(serverDir, "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load openapi: %v", err)
	}
	prop := doc.Components.Schemas["RunContext"].Value.Properties["stage"]
	var spec []string
	for _, v := range prop.Value.Enum {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("non-string stage enum value %v", v)
		}
		if s == "" {
			continue
		}
		spec = append(spec, s)
	}
	want := slices.Clone(runStages)
	slices.Sort(spec)
	slices.Sort(want)
	if !slices.Equal(spec, want) {
		t.Fatalf("openapi RunContext.stage enum = %v, Go runStages = %v", spec, want)
	}
}
