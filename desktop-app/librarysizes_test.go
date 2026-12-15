package main

import (
	"encoding/json"
	"testing"
)

func TestAFolderStartCarriesTheListedSizes(t *testing.T) {
	noteListedSize("http://192.0.2.5:55555/content/01.mp3", 86400000)
	in := `{"items":[{"url":"http://192.0.2.5:55555/content/01.mp3","title":"One","duration_sec":3600},` +
		`{"url":"http://192.0.2.5:55555/content/02.mp3","title":"Two"},` +
		`{"url":"http://192.0.2.5:55555/content/01.mp3","size":5}],"start":0,"shuffle":false}`
	var got struct {
		Items []struct {
			URL  string `json:"url"`
			Size int64  `json:"size"`
		} `json:"items"`
		Start   *int  `json:"start"`
		Shuffle *bool `json:"shuffle"`
	}
	if err := json.Unmarshal([]byte(withListedSizes(in)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 3 || got.Items[0].Size != 86400000 || got.Items[1].Size != 0 || got.Items[2].Size != 5 {
		t.Errorf("items = %+v, want the listed size on the first only (the third keeps its own)", got.Items)
	}
	if got.Start == nil || got.Shuffle == nil {
		t.Errorf("the rest of the payload was lost: %+v", got)
	}
	if out := withListedSizes(`not json`); out != `not json` {
		t.Errorf("an unparsable payload was changed: %q", out)
	}
	plain := `{"items":[{"url":"http://192.0.2.5:55555/content/09.mp3"}]}`
	if out := withListedSizes(plain); out != plain {
		t.Errorf("a payload with nothing to add was rewritten: %q", out)
	}
}
