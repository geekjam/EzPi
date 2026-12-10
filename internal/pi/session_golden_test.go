package pi

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/sessions/*.golden.jsonl")

// TestSessionGolden reads every hand-written v3 sample, rewrites it in ezpi's
// canonical JSONL form, and compares the golden file field by field. The
// comparison is semantic: unknown fields must survive and only field order may
// change.
func TestSessionGolden(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "sessions", "*.jsonl"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no session samples found")
	}
	sort.Strings(files)
	for _, file := range files {
		if strings.HasSuffix(file, ".golden.jsonl") {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(file), ".jsonl")
		t.Run(name, func(t *testing.T) {
			session, err := ReadSession(file)
			if err != nil {
				t.Fatalf("ReadSession: %v", err)
			}
			var out strings.Builder
			if err := session.WriteJSONL(&out); err != nil {
				t.Fatalf("WriteJSONL: %v", err)
			}
			golden := strings.TrimSuffix(file, ".jsonl") + ".golden.jsonl"
			if *updateGolden {
				if err := os.WriteFile(golden, []byte(out.String()), 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read golden (run go test ./internal/pi -update): %v", err)
			}
			compareSessionLines(t, name, strings.Split(strings.TrimRight(string(want), "\n"), "\n"), strings.Split(strings.TrimRight(out.String(), "\n"), "\n"))
		})
	}
}

func compareSessionLines(t *testing.T, name string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s: line count = %d, want %d", name, len(got), len(want))
	}
	for i := range want {
		var wantValue, gotValue any
		if err := json.Unmarshal([]byte(want[i]), &wantValue); err != nil {
			t.Fatalf("%s line %d: golden is not JSON: %v", name, i+1, err)
		}
		if err := json.Unmarshal([]byte(got[i]), &gotValue); err != nil {
			t.Fatalf("%s line %d: output is not JSON: %v", name, i+1, err)
		}
		if !reflect.DeepEqual(wantValue, gotValue) {
			wantJSON, _ := json.Marshal(wantValue)
			gotJSON, _ := json.Marshal(gotValue)
			t.Errorf("%s line %d differs:\nwant %s\ngot  %s", name, i+1, wantJSON, gotJSON)
		}
	}
}
