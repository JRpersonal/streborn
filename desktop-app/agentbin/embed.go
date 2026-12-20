//go:build !strctl

package agentbin

import (
	_ "embed"
)

//go:embed streborn-armv7l
var armBinary []byte

//go:embed go-librespot-armv7l
var goLibrespotBinary []byte
