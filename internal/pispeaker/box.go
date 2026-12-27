package pispeaker

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// BoxHandler emulates the small part of the Bose firmware's :8090 HTTP API
// that the desktop app reads to enrich a discovered speaker: /info (name,
// deviceID, type), /now_playing (the same XML as /api/status), /sources and
// /volume. The app's probe and settings tab use these; nothing here is
// required for playback through the Pi's own output.
func (s *Speaker) BoxHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /info", s.handleBoxInfo)
	mux.HandleFunc("GET /now_playing", s.handleBoxNowPlaying)
	mux.HandleFunc("GET /sources", s.handleBoxSources)
	mux.HandleFunc("GET /volume", s.handleBoxVolume)
	mux.HandleFunc("POST /volume", s.handleBoxVolumeSet)
	mux.HandleFunc("GET /bass", s.handleBoxBassXML)
	mux.HandleFunc("GET /bassCapabilities", s.handleBoxBassCapabilitiesXML)
	mux.HandleFunc("GET /capabilities", s.handleBoxCapabilitiesXML)
	mux.HandleFunc("GET /networkInfo", s.handleBoxNetworkInfoXML)
	mux.HandleFunc("GET /getZone", s.handleBoxGetZoneXML)
	mux.HandleFunc("GET /getGroup", s.handleBoxGetGroupXML)
	// The status page at "/" reads the same JSON as the agent's
	// /api/nowplaying, so it must be answered on this port too.
	mux.HandleFunc("GET /api/nowplaying", s.handleNowPlayingJSON)
	mux.HandleFunc("GET /{$}", s.handleIndex)
	return mux
}

func writeXML(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}

func (s *Speaker) handleBoxInfo(w http.ResponseWriter, _ *http.Request) {
	ip, _, _ := lanInterface()
	writeXML(w, s.InfoXML(ip))
}

func (s *Speaker) handleBoxNowPlaying(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, s.NowPlayingXML())
}

func (s *Speaker) handleBoxSources(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><sources>`+
		`<sourceItem source="UPNP" sourceAccount="UpnPUserName" status="READY" isLocal="false" multiroomallowed="false">STR Pi</sourceItem>`+
		`</sources>`)
}

func (s *Speaker) handleBoxVolume(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	muted := "false"
	if snap.Muted {
		muted = "true"
	}
	writeXML(w, fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" ?><volume><targetvolume>%d</targetvolume><actualvolume>%d</actualvolume><muteenabled>%s</muteenabled></volume>`,
		snap.Volume, snap.Volume, muted))
}

// handleBoxVolumeSet accepts the firmware's POST /volume body
// (<volume>N</volume>) so a phone remote or Home Assistant integration that
// still speaks the Bose protocol can also set the level.
func (s *Speaker) handleBoxVolumeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value int `xml:",chardata"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err := xml.Unmarshal(body, &req); err != nil {
		writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><volume><targetvolume>0</targetvolume><actualvolume>0</actualvolume></volume>`)
		return
	}
	v := s.SetVolume(req.Value)
	writeXML(w, fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" ?><volume><targetvolume>%d</targetvolume><actualvolume>%d</actualvolume></volume>`, v, v))
}

func (s *Speaker) handleBoxBassXML(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><bass><targetbass>0</targetbass><actualbass>0</actualbass></bass>`)
}

func (s *Speaker) handleBoxBassCapabilitiesXML(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><bassCapabilities><bassAvailable>false</bassAvailable><bassMin>0</bassMin><bassMax>0</bassMax><bassDefault>0</bassDefault></bassCapabilities>`)
}

func (s *Speaker) handleBoxCapabilitiesXML(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><capabilities><clockDisplay>false</clockDisplay></capabilities>`)
}

func (s *Speaker) handleBoxNetworkInfoXML(w http.ResponseWriter, _ *http.Request) {
	ip, mac, _ := lanInterface()
	if ip == "" {
		ip = "127.0.0.1"
	}
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?>`+
		fmt.Sprintf(`<networkInfo wifiProfileCount="0"><interfaces><interface type="WIFI" name="wlan0" macAddress="%s" ipAddress="%s" ssid="" frequencyKHz="0" state="NETWORK_CONNECTED" signal="good" mode="NORMAL"/></interfaces></networkInfo>`,
			xmlEscape(strings.ToUpper(mac)), xmlEscape(ip)))
}

func (s *Speaker) handleBoxGetZoneXML(w http.ResponseWriter, _ *http.Request) {
	writeXML(w, `<?xml version="1.0" encoding="UTF-8" ?><zone />`)
}

func (s *Speaker) handleBoxGetGroupXML(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}
