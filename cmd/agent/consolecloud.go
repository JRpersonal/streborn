package main

// The Lifestyle console experiment (discussion #2091) has ended.
//
// A Lifestyle 650 console draws its TV page with a second computer behind the
// SoundTouch module and shows "Loading" forever since the Bose cloud went
// dark. Four agent releases looked at why and whether STR can help:
//
//   - v1.20.2 recorded the console's lookups and connections on the internal
//     USB link (usb0): it asks for streaming.bose.com, content.api.bose.io,
//     streamingoauth.bose.com, worldwide.bose.com and downloads.bose.com, and
//     reaches the real cloud, which answers 401 and 404.
//   - v1.20.3 and v1.20.4 pointed the first three names at STR on that link.
//     The console completed the TLS handshake with STR and hung up within a
//     third of a second without sending a request, every time.
//   - v1.20.5 took the redirect away again and measured the console against
//     the real cloud: there it sends its requests.
//
// So the console only trusts Bose's own certificate, and STR cannot stand in
// for the cloud on its side. The agent now leaves the console's connections
// alone: no name of the console's is redirected, dnsmasq is never signalled,
// and nothing records the link's packets. The console_tls section keeps
// saying so, so a bundle from a console speaker tells why nothing happens.

// consoleExperimentEnded is the state every console_tls section reports.
const consoleExperimentEnded = "ended: the console only accepts Bose's own certificate, so STR leaves its connections alone (#2091)"

// consoleTrafficEnded is what internal_link.console_traffic reports since the
// link's packet recorder was taken out with the experiment.
const consoleTrafficEnded = "off: the console experiment has ended (#2091), the link's packets are not recorded"

// consoleTLSDebugSection is the console_tls section of a diagnostic.
func consoleTLSDebugSection() any {
	return map[string]any{
		"experiment": map[string]string{"state": consoleExperimentEnded},
	}
}
