package main

import (
	"encoding/json"
	"sync"
)

// The size a media server lists for each track (DIDL res@size), remembered
// from the Library's browses and searches so a play or a folder start can
// hand it to the speaker's agent (#2563). The agent plays a file whose server
// streams it without a Content-Length through its own relay WITH a length;
// without one the speaker's player reads ahead until its memory is full. The
// frontend's play calls stay as they are: the size rides along here.

const listedSizesCap = 2048

var listedSizes struct {
	mu    sync.Mutex
	byURL map[string]int64
	order []string
}

// noteListedSize remembers the size listed for url; a size of 0 is ignored.
func noteListedSize(url string, size int64) {
	if url == "" || size <= 0 {
		return
	}
	listedSizes.mu.Lock()
	defer listedSizes.mu.Unlock()
	if listedSizes.byURL == nil {
		listedSizes.byURL = make(map[string]int64)
	}
	if _, have := listedSizes.byURL[url]; !have {
		listedSizes.order = append(listedSizes.order, url)
		if len(listedSizes.order) > listedSizesCap {
			delete(listedSizes.byURL, listedSizes.order[0])
			listedSizes.order = listedSizes.order[1:]
		}
	}
	listedSizes.byURL[url] = size
}

// listedSize is the size listed for url, 0 when unknown.
func listedSize(url string) int64 {
	listedSizes.mu.Lock()
	defer listedSizes.mu.Unlock()
	return listedSizes.byURL[url]
}

// withListedSizes adds the listed size to every item of a /api/queue payload
// that carries none. Everything else in the payload is passed on as it was;
// a payload that does not parse, or has nothing to add, comes back unchanged.
func withListedSizes(payload string) string {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &top); err != nil {
		return payload
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(top["items"], &items); err != nil {
		return payload
	}
	added := false
	for _, it := range items {
		if _, has := it["size"]; has {
			continue
		}
		var url string
		if err := json.Unmarshal(it["url"], &url); err != nil {
			continue
		}
		if size := listedSize(url); size > 0 {
			b, _ := json.Marshal(size)
			it["size"] = b
			added = true
		}
	}
	if !added {
		return payload
	}
	b, err := json.Marshal(items)
	if err != nil {
		return payload
	}
	top["items"] = b
	out, err := json.Marshal(top)
	if err != nil {
		return payload
	}
	return string(out)
}
