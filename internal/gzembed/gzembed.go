// Package gzembed reads files the agent embeds gzip-compressed. Speakers with
// 27 MB of NAND have little room left for the agent, so text assets go into the
// binary packed. gen writes the packed copy next to the file that is edited.
package gzembed

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
)

// maxInflated bounds what one embedded file may inflate to.
const maxInflated = 8 << 20

// Inflate returns the content of an embedded gzip file.
func Inflate(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxInflated+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxInflated {
		return nil, fmt.Errorf("gzembed: file inflates past %d bytes", maxInflated)
	}
	return out, nil
}
