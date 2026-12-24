package uv

import (
	"encoding/json"
	"testing"
)

func TestAllYankedWhenNewestHasOnlyYankedFiles(t *testing.T) {
	const fixture = `{"releases":{"2.0.0":[{"yanked":true},{"yanked":true}],"1.0.0":[{"yanked":false}]}}`
	var doc pypiDoc
	if err := json.Unmarshal([]byte(fixture), &doc); err != nil {
		t.Fatal(err)
	}
	if !allYanked(doc.Releases["2.0.0"]) {
		t.Fatal("newest release with only yanked files must be allYanked")
	}
}
