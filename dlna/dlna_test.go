package dlna

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// TestPickPlayableRes guards the #139 fix: a DLNA server (Synology) that lists a
// transcoded res before the original must not make STR pick the transcode, which
// left the Bose renderer stuck at "stream starting". The original (DLNA.ORG_CI=0)
// HTTP audio res must win regardless of order, and a single ordinary res must be
// returned unchanged so currently-working libraries do not regress.
func TestPickPlayableRes(t *testing.T) {
	orig := didlR{
		ProtocolInfo: "http-get:*:audio/flac:DLNA.ORG_PN=FLAC;DLNA.ORG_OP=01;DLNA.ORG_CI=0",
		Value:        "http://nas:50002/orig/Songbird.flac",
	}
	transcode := didlR{
		ProtocolInfo: "http-get:*:audio/L16;rate=44100;channels=2:DLNA.ORG_CI=1;DLNA.ORG_OP=00",
		Value:        "http://nas:50002/transcode/Songbird.pcm",
	}

	// Transcode listed first: must still pick the original.
	if got := pickPlayableRes([]didlR{transcode, orig}); got.Value != orig.Value {
		t.Errorf("transcode-first: picked %q, want original %q", got.Value, orig.Value)
	}
	// Original first: unchanged.
	if got := pickPlayableRes([]didlR{orig, transcode}); got.Value != orig.Value {
		t.Errorf("original-first: picked %q, want original %q", got.Value, orig.Value)
	}
	// Single ordinary res: returned as-is (no regression for normal libraries).
	single := didlR{ProtocolInfo: "http-get:*:audio/mpeg:*", Value: "http://nas/x.mp3"}
	if got := pickPlayableRes([]didlR{single}); got.Value != single.Value {
		t.Errorf("single res: picked %q, want %q", got.Value, single.Value)
	}
	// A non-HTTP res first (e.g. internal) must lose to the HTTP audio res.
	internal := didlR{ProtocolInfo: "internal:*:audio/flac:*", Value: "file:///vol/Songbird.flac"}
	if got := pickPlayableRes([]didlR{internal, orig}); got.Value != orig.Value {
		t.Errorf("non-http-first: picked %q, want %q", got.Value, orig.Value)
	}
	// Empty list is safe.
	if got := pickPlayableRes(nil); got.Value != "" {
		t.Errorf("empty: want zero res, got %q", got.Value)
	}
}

// TestParseBrowseResponse_StripsIllegalXMLChars guards #262: a DLNA server that
// surfaced an ID3 comment/genre with a raw U+0001 control character made the
// strict XML parser reject the entire folder ("illegal character code U+0001").
// The offending character must be stripped so the rest of the listing parses.
func TestParseBrowseResponse_StripsIllegalXMLChars(t *testing.T) {
	didl := "&lt;DIDL-Lite&gt;&lt;item id=\"1\" parentID=\"0\"&gt;&lt;title&gt;Song\x01 One&lt;/title&gt;" +
		"&lt;class&gt;object.item.audioItem.musicTrack&lt;/class&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;"
	soap := "<?xml version=\"1.0\"?>\n<Envelope><Body><BrowseResponse><Result>" + didl +
		"</Result><NumberReturned>1</NumberReturned><TotalMatches>1</TotalMatches></BrowseResponse></Body></Envelope>"
	res, err := parseBrowseResponse([]byte(soap))
	if err != nil {
		t.Fatalf("parseBrowseResponse must tolerate U+0001, got error: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("want 1 item, got %d", len(res.Items))
	}
	if res.Items[0].Title != "Song One" {
		t.Errorf("title = %q, want %q (control char stripped)", res.Items[0].Title, "Song One")
	}
}

// #1301: an album folder carries its own cover (upnp:albumArtURI on the
// container). It is parsed so a folder key whose tracks carry no cover can
// fall back to it.
func TestParseBrowseResponse_ContainerAlbumArt(t *testing.T) {
	didl := `&lt;DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"&gt;` +
		`&lt;container id="10" parentID="1" childCount="12"&gt;&lt;dc:title&gt;Album&lt;/dc:title&gt;` +
		`&lt;upnp:class&gt;object.container.album.musicAlbum&lt;/upnp:class&gt;` +
		`&lt;upnp:albumArtURI&gt; http://192.0.2.1:9790/minimserver/*/Music/Album/folder.jpg &lt;/upnp:albumArtURI&gt;` +
		`&lt;/container&gt;` +
		`&lt;container id="11" parentID="1" childCount="3"&gt;&lt;dc:title&gt;No cover&lt;/dc:title&gt;&lt;/container&gt;` +
		`&lt;/DIDL-Lite&gt;`
	soap := "<?xml version=\"1.0\"?>\n<Envelope><Body><BrowseResponse><Result>" + didl +
		"</Result><NumberReturned>2</NumberReturned><TotalMatches>2</TotalMatches></BrowseResponse></Body></Envelope>"
	res, err := parseBrowseResponse([]byte(soap))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Containers) != 2 {
		t.Fatalf("want 2 containers, got %d", len(res.Containers))
	}
	if got, want := res.Containers[0].AlbumArtURL, "http://192.0.2.1:9790/minimserver/*/Music/Album/folder.jpg"; got != want {
		t.Errorf("container art = %q, want %q", got, want)
	}
	if got := res.Containers[1].AlbumArtURL; got != "" {
		t.Errorf("container without art: got %q", got)
	}
	if res.Containers[0].Title != "Album" || res.Containers[0].ChildCount != 12 {
		t.Errorf("container fields lost: %+v", res.Containers[0])
	}
}

// TestDescribeServer covers the manual add-server fallback (#341): a
// valid MediaServer description must resolve to a populated Server
// with an absolute ContentDirectory control URL, and a device without
// a ContentDirectory service (or a non-XML response) must error so
// the app does not persist an unusable manual entry.
func TestDescribeServer(t *testing.T) {
	const goodXML = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
    <friendlyName>Test Media Server</friendlyName>
    <manufacturer>ACME</manufacturer>
    <modelName>MediaBox 3000</modelName>
    <UDN>uuid:test-1234</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <controlURL>/ctl/ContentDir</controlURL>
      </service>
    </serviceList>
  </device>
</root>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rootDesc.xml":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write([]byte(goodXML))
		case "/no-cds.xml":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><root><device><UDN>uuid:x</UDN><friendlyName>Router</friendlyName></device></root>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got, err := DescribeServer(context.Background(), srv.URL+"/rootDesc.xml")
	if err != nil {
		t.Fatalf("DescribeServer: %v", err)
	}
	if got.UDN != "uuid:test-1234" || got.FriendlyName != "Test Media Server" {
		t.Errorf("server = %+v, want UDN uuid:test-1234 / Test Media Server", got)
	}
	if got.CDSControlURL != srv.URL+"/ctl/ContentDir" {
		t.Errorf("CDSControlURL = %q, want %q", got.CDSControlURL, srv.URL+"/ctl/ContentDir")
	}

	if _, err := DescribeServer(context.Background(), srv.URL+"/no-cds.xml"); err == nil {
		t.Error("device without ContentDirectory: want error, got nil")
	}
	if _, err := DescribeServer(context.Background(), srv.URL+"/missing.xml"); err == nil {
		t.Error("404 description: want error, got nil")
	}
}

// TestFindServerExitsEarlyOnMatch guards the #733 latency fix: a browse tap
// must not sit out the full SSDP listen window when the server it resolves is
// already describable. The server is seeded through the NOTIFY cache (the
// discovery input that needs no live SSDP on the test host); FindServer must
// return it long before the window closes.
func TestFindServerExitsEarlyOnMatch(t *testing.T) {
	const xml = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
    <friendlyName>Early Exit NAS</friendlyName>
    <UDN>uuid:early-exit-1</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <controlURL>/ctl/ContentDir</controlURL>
      </service>
    </serviceList>
  </device>
</root>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(xml))
	}))
	defer srv.Close()

	usn := "uuid:early-exit-1::urn:schemas-upnp-org:device:MediaServer:1"
	alive := notifyPacket(
		"CACHE-CONTROL: max-age=1800",
		"LOCATION: "+srv.URL+"/rootDesc.xml",
		"NT: urn:schemas-upnp-org:device:MediaServer:1",
		"NTS: ssdp:alive",
		"USN: "+usn,
	)
	if got := announces.handlePacket(alive, time.Now()); got != "alive" {
		t.Fatalf("seeding the announce cache: action = %q", got)
	}
	defer announces.handlePacket(notifyPacket(
		"NT: urn:schemas-upnp-org:device:MediaServer:1",
		"NTS: ssdp:byebye",
		"USN: "+usn,
	), time.Now())

	window := 10 * time.Second
	begin := time.Now()
	match, ok, _, err := FindServer(context.Background(), window, func(s Server) bool {
		return s.UDN == "uuid:early-exit-1"
	})
	took := time.Since(begin)
	if err != nil {
		t.Fatalf("FindServer: %v", err)
	}
	if !ok || match.UDN != "uuid:early-exit-1" || match.FriendlyName != "Early Exit NAS" {
		t.Fatalf("match = %+v ok = %v, want the seeded server", match, ok)
	}
	// Generous bound for a loaded CI host; the point is "well before the
	// window closes", not a benchmark.
	if took >= window/2 {
		t.Errorf("FindServer took %v with a %v window: the early exit did not fire", took, window)
	}
}

// qnapHost mimics the field case: one NAS announcing a minidlna MediaServer:1
// on one description AND its admin web server as a NAS:1 device that lists
// ContentDirectory:1 but answers Browse with an HTML 404. browsable flips the
// NAS:1 control URL to a real BrowseResponse, for the "a non-MediaServer device
// that genuinely works stays" half.
func qnapHost(t *testing.T, browsable bool) *httptest.Server {
	t.Helper()
	const mediaXML = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
    <friendlyName>NAS Media Server</friendlyName>
    <UDN>uuid:qnap-media-1</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <controlURL>/ctl/ContentDir</controlURL>
      </service>
    </serviceList>
  </device>
</root>`
	const nasXML = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:NAS:1</deviceType>
    <friendlyName>NAS Admin</friendlyName>
    <UDN>uuid:qnap-nas-1</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <controlURL>/upnpd/control/cds</controlURL>
      </service>
    </serviceList>
  </device>
</root>`
	const browseOK = `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:BrowseResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><Result></Result><NumberReturned>0</NumberReturned><TotalMatches>0</TotalMatches></u:BrowseResponse></s:Body></s:Envelope>`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rootDesc.xml":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write([]byte(mediaXML))
		case "/upnpd/nas.xml":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write([]byte(nasXML))
		case "/ctl/ContentDir":
			w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
			_, _ = w.Write([]byte(browseOK))
		case "/upnpd/control/cds":
			if browsable {
				w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
				_, _ = w.Write([]byte(browseOK))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Strict//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-strict.dtd"><html xmlns="http://www.w3.org/1999/xhtml"><head><title>404 - Not Found</title></head><body><h1>404 - Not Found</h1></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
}

// TestNASDeviceWithBrokenCDSIsNotOffered guards the QNAP field case: the NAS:1
// admin device advertised ContentDirectory but every Browse got an HTML 404, and
// it was the only entry of that NAS the Library offered. Only the MediaServer
// on the same host may be offered, through both DescribeServer and discovery.
func TestNASDeviceWithBrokenCDSIsNotOffered(t *testing.T) {
	srv := qnapHost(t, false)
	defer srv.Close()

	media, err := DescribeServer(context.Background(), srv.URL+"/rootDesc.xml")
	if err != nil {
		t.Fatalf("MediaServer: %v", err)
	}
	if media.CDSDeviceType != "urn:schemas-upnp-org:device:MediaServer:1" {
		t.Errorf("CDSDeviceType = %q, want the MediaServer device type", media.CDSDeviceType)
	}
	_, err = DescribeServer(context.Background(), srv.URL+"/upnpd/nas.xml")
	if !errors.Is(err, ErrNotBrowsable) {
		t.Fatalf("NAS:1 with an HTML-404 ContentDirectory: err = %v, want ErrNotBrowsable", err)
	}

	// Discovery: seed both locations through the NOTIFY cache, the input that
	// needs no live SSDP on the test host.
	seed := func(usn, nt, loc string) func() {
		if got := announces.handlePacket(notifyPacket(
			"CACHE-CONTROL: max-age=1800", "LOCATION: "+loc, "NT: "+nt,
			"NTS: ssdp:alive", "USN: "+usn), time.Now()); got != "alive" {
			t.Fatalf("seeding %s: action = %q", loc, got)
		}
		return func() {
			announces.handlePacket(notifyPacket("NT: "+nt, "NTS: ssdp:byebye", "USN: "+usn), time.Now())
		}
	}
	defer seed("uuid:qnap-media-1::urn:schemas-upnp-org:device:MediaServer:1",
		"urn:schemas-upnp-org:device:MediaServer:1", srv.URL+"/rootDesc.xml")()
	defer seed("uuid:qnap-nas-1::urn:schemas-upnp-org:service:ContentDirectory:1",
		"urn:schemas-upnp-org:service:ContentDirectory:1", srv.URL+"/upnpd/nas.xml")()

	found, err := DiscoverServers(context.Background(), 2*time.Second)
	if err != nil {
		t.Fatalf("DiscoverServers: %v", err)
	}
	var gotMedia, gotNAS bool
	for _, s := range found {
		switch s.UDN {
		case "uuid:qnap-media-1":
			gotMedia = true
		case "uuid:qnap-nas-1":
			gotNAS = true
		}
	}
	if !gotMedia {
		t.Error("the MediaServer on the NAS was not offered")
	}
	if gotNAS {
		t.Error("the NAS:1 admin device whose Browse answers HTML 404 was offered")
	}
}

// TestNonMediaServerDeviceThatBrowsesIsKept is the other half: a device that is
// not typed MediaServer but answers Browse properly (a user may already have it
// enabled on a speaker) must keep working.
func TestNonMediaServerDeviceThatBrowsesIsKept(t *testing.T) {
	srv := qnapHost(t, true)
	defer srv.Close()
	s, err := DescribeServer(context.Background(), srv.URL+"/upnpd/nas.xml")
	if err != nil {
		t.Fatalf("browsable NAS:1 device rejected: %v", err)
	}
	if s.CDSDeviceType != "urn:schemas-upnp-org:device:NAS:1" || s.CDSControlURL != srv.URL+"/upnpd/control/cds" {
		t.Errorf("server = %+v", s)
	}
}

// TestDescriptionSOAPFaultIsARefusal: the QNAP media server answered the PC's
// rootDesc.xml fetch with a SOAP envelope (while the speaker got the real
// description). That must come back as a refusal the UI can explain, and be
// listed by RecentRefusals until the server describes itself again.
func TestDescriptionSOAPFaultIsARefusal(t *testing.T) {
	var refuse atomic.Bool
	refuse.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() {
			w.Header().Set("Content-Type", "text/xml")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>501</errorCode><errorDescription>Action Failed</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`))
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><root><device><deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType><UDN>uuid:refuser</UDN><serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType><controlURL>/ctl</controlURL></service></serviceList></device></root>`))
	}))
	defer srv.Close()
	loc := srv.URL + "/rootDesc.xml"

	_, err := DescribeServer(context.Background(), loc)
	var rerr *DescriptionRefusedError
	if !errors.As(err, &rerr) {
		t.Fatalf("err = %v, want a DescriptionRefusedError", err)
	}
	msg := err.Error()
	for _, want := range []string{"refuses this computer", "UPnP error 501", "allow this computer"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
	listed := func() bool {
		for _, r := range RecentRefusals() {
			if r.Location == loc {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Error("the refusal is not listed by RecentRefusals")
	}

	refuse.Store(false)
	if _, err := DescribeServer(context.Background(), loc); err != nil {
		t.Fatalf("after the server allows us: %v", err)
	}
	if listed() {
		t.Error("a successful description did not clear the refusal")
	}
}

func TestBodySnippet(t *testing.T) {
	long := strings.Repeat("é", 400) // 2 bytes each: the cut lands mid-rune
	got := bodySnippet([]byte(long))
	if len(got) > 300 || !utf8.ValidString(got) {
		t.Errorf("snippet len %d valid %v", len(got), utf8.ValidString(got))
	}
	if got := bodySnippet([]byte("a\r\nb\x00c")); got != "a  b c" {
		t.Errorf("control chars: got %q", got)
	}
}

func TestStripIllegalXMLChars(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"clean", "Hello World", "Hello World"},
		{"keeps tab/newline/cr", "a\tb\nc\rd", "a\tb\nc\rd"},
		{"drops U+0001", "Song\x01 One", "Song One"},
		{"drops vertical tab and form feed", "a\x0Bb\x0Cc", "abc"},
		{"keeps unicode", "Café é你", "Café é你"},
	} {
		if got := string(stripIllegalXMLChars([]byte(tc.in))); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSearchCriteriaCoversArtistAndAlbum guards the #666 half that lives in this
// package: the phone remote's fast path used to ask only for dc:title, so a
// query for an artist or an album name came back empty from a server that has
// the track (measured on a FRITZ!Box 6690: the artist query went from zero hits
// to one when the criteria was widened). The desktop Library filters a loaded
// folder over title, artist and album, so the two must ask the same question.
func TestSearchCriteriaCoversArtistAndAlbum(t *testing.T) {
	// The body travels over a channel rather than a plain variable: the handler
	// runs on its own goroutine.
	bodies := make(chan string, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- string(b)
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		w.Write([]byte(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:SearchResponse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><Result></Result><NumberReturned>0</NumberReturned><TotalMatches>0</TotalMatches></u:SearchResponse></s:Body></s:Envelope>`))
	}))
	defer ts.Close()

	srv := Server{CDSControlURL: ts.URL}
	if _, err := Search(context.Background(), srv, `Adri"anne`, 10); err != nil {
		t.Fatalf("search: %v", err)
	}
	got := <-bodies
	for _, want := range []string{"dc:title contains", "upnp:artist contains", "upnp:album contains"} {
		if !strings.Contains(got, want) {
			t.Errorf("the widened criteria is missing %q: %s", want, got)
		}
	}
	// A quote the user typed must stay escaped so it cannot terminate the
	// criteria string.
	if !strings.Contains(got, `Adri\&#34;anne`) && !strings.Contains(got, `Adri\"anne`) {
		t.Errorf("a typed quote is not escaped in the criteria: %s", got)
	}

	// The narrow retry, for servers that index nothing but the title, must stay
	// title-only: it is what makes them answer at all.
	if _, err := SearchTitleOnly(context.Background(), srv, "symbol", 10); err != nil {
		t.Fatalf("title-only search: %v", err)
	}
	got = <-bodies
	if strings.Contains(got, "upnp:artist contains") {
		t.Errorf("SearchTitleOnly must not widen the criteria: %s", got)
	}
}

// #2563: res@size is kept, so a file whose server streams it without a
// Content-Length can still reach the speaker with its length.
func TestParseBrowseResponse_ResSize(t *testing.T) {
	didl := `&lt;DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/"&gt;` +
		`&lt;item id="1" parentID="0"&gt;&lt;dc:title&gt;Concert&lt;/dc:title&gt;` +
		`&lt;res protocolInfo="http-get:*:audio/mpeg:*" duration="1:00:00" size="86400000"&gt;http://192.0.2.1:55555/content/01.mp3&lt;/res&gt;&lt;/item&gt;` +
		`&lt;item id="2" parentID="0"&gt;&lt;dc:title&gt;No size&lt;/dc:title&gt;` +
		`&lt;res protocolInfo="http-get:*:audio/mpeg:*" size="?"&gt;http://192.0.2.1:55555/content/02.mp3&lt;/res&gt;&lt;/item&gt;` +
		`&lt;/DIDL-Lite&gt;`
	soap := "<?xml version=\"1.0\"?>\n<Envelope><Body><BrowseResponse><Result>" + didl +
		"</Result><NumberReturned>2</NumberReturned><TotalMatches>2</TotalMatches></BrowseResponse></Body></Envelope>"
	res, err := parseBrowseResponse([]byte(soap))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("want 2 items, got %d", len(res.Items))
	}
	if got := res.Items[0].SizeBytes; got != 86400000 {
		t.Errorf("size = %d, want 86400000", got)
	}
	if got := res.Items[1].SizeBytes; got != 0 {
		t.Errorf("malformed size = %d, want 0", got)
	}
}
