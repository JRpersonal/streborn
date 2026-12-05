# LAN Stream Source

STR can browse stations from a stream server running on the local network. The
server owns its authentication and provider-specific setup. STR reads the
station list and sends the selected station's playable URL to the speaker.

The only server that speaks this contract today is the
[SiriusXM LAN Sidecar](https://github.com/sqhswm9pbb-rgb/SiriusXM-Sidecar), so
the app presents it as SiriusXM. Its API has no name or info endpoint
(`/api/health` answers only `{"status":"ok"}`), so the name comes from the app.

Set up the address in **Music services**, in the **SiriusXM** section: enter
the server's LAN address, for example `http://192.0.2.10:8765`, and press
**Save and check**. The app saves it only once the server answers with its
station list (in `localStorage` under `str.streamSourceBaseURL`, the key the
earlier "Stream source" panel used, so an address saved there carries over).
Use the server computer's LAN address rather than `localhost` or `127.0.0.1`:
the speaker fetches the audio directly, so loopback addresses would refer to
the speaker itself.

Once an address is saved, the radio search (**Listen to music**, or **Radio**
in UI 2.0) shows a fold named **SiriusXM (server in your network)** that lists
the server's stations and plays them on the selected speaker. Without a saved
address the fold is not shown. Removing the address in Music services hides it
again at once.

## API contract

`GET {base}/api/stations` returns a JSON array or an object with a `stations`
array. Each station has an opaque `id`, a display `name`, and an optional
`stream_type`:

```json
[{"id":"station-1","name":"Example Station","stream_type":"audio"}]
```

When `stream_type` is `audio` or omitted, `GET {base}/api/stations/{id}/stream`
is the speaker-playable audio endpoint. STR returns that URL without requesting
it, so selecting a station does not open and discard a live stream session.

When `stream_type` is `json`, the same endpoint returns JSON containing `url`
or `stream_url`, and optionally `title` or `now_playing`. The returned URL must
use HTTP or HTTPS and be reachable by the speaker.

The stream server must make its audio endpoint reachable from the speaker and
keep any credentials or provider-specific logic on the server.
