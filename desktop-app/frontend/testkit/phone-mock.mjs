// testkit/phone-mock.mjs: everything the phone remote (the page every STR
// speaker serves, internal/webui/assets/index.html) asks the network for,
// answered from demo data. Runs in Node as a Playwright route handler for
// '**/*':
//
//   const phone = phoneHandler({ indexHTML, iconPNG });
//   await context.route('**/*', phone.handle);
//   phone.calls      // [{ method, url, body, t }] every request it answered
//   phone.unmocked   // Set of 'GET /api/x' paths it had no model for (answered {})
//   phone.options    // mutable: grouped, view, overrides, presetRows, row2, playing
//
// It serves the placeholder origin http://demobox.local:8888, the
// radio-browser.info search the page makes from the phone, and a fake art
// host; every other request is aborted, so nothing leaves the browser.
// options.wifi replaces PHONE.WIFI, the answer of /api/wifi.
// options.battery is the charge a Portable reports with /api/status, such as
// '15,battery'.
// overrides maps a path to { status, body } or { abort: true }.
//
// The second row of keys (#1110): presetRows (default true) makes the agent
// version say presetRows "2", false answers like an agent without the row;
// row2 (default false) adds PHONE.PRESETS_ROW2 to the presets; playing
// { name, loc, key } replaces what the speaker plays (key is the
// X-STR-Playing-Key header, default '2').
//
// keyNotes (set on options at runtime) is what Spotify key presses ended with
// in the background (internal/webui/keyoutcome.go): [{ slot, code, ageSec,
// id?, account? }], served inside /api/status as the agent does.

import { PHONE, withKeyNotes } from './demo-data.mjs';

export function phoneHandler({ indexHTML, iconPNG, view = '', grouped = false, overrides = {}, presetRows = true, row2 = false, playing = null } = {}) {
  const options = { view, grouped, overrides, presetRows, row2, playing };
  const calls = [];
  const unmocked = new Set();

  async function handle(route) {
    const req = route.request();
    const u = new URL(req.url());
    calls.push({ method: req.method(), url: req.url(), body: req.postData(), t: Date.now() });
    const json = (body) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });

    if (u.origin === PHONE.ART_HOST) {
      const k = u.pathname.replace(/^.*\//, '').replace(/\.svg$/, '');
      const [letter, bg] = PHONE.COVERS[k] || ['?', '#555'];
      return route.fulfill({ status: 200, contentType: 'image/svg+xml', body: PHONE.coverSVG(letter, bg) });
    }
    if (/radio-browser\.info$/.test(u.hostname)) return json(PHONE.STATIONS);
    // Stereo pair (#2796), on this speaker and, as on real ones, on another
    // origin: options.stereo = { self, peers: { ip: state }, zone, answer, undo, log }.
    if (u.pathname === '/api/box/stereo') {
      const st = options.stereo;
      if (!st) return u.origin === PHONE.ORIGIN ? json({}) : route.abort();
      const own = u.origin === PHONE.ORIGIN;
      const state = own ? st.self : (st.peers || {})[u.hostname];
      if (!state) return route.abort('connectionrefused');
      const headers = own ? {} : { 'Access-Control-Allow-Origin': PHONE.ORIGIN, 'Access-Control-Allow-Headers': 'Content-Type' };
      if (req.method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
      if (req.method() !== 'POST') return route.fulfill({ status: 200, headers, contentType: 'application/json', body: JSON.stringify(state) });
      const body = req.postDataJSON();
      (st.log ||= []).push({ to: own ? 'self' : u.hostname, ...body });
      const [status, answer] = (st.answer && st.answer(body, own)) || [200, { ok: true }];
      return route.fulfill({ status, headers, contentType: 'application/json', body: JSON.stringify(answer) });
    }

    if (u.origin !== PHONE.ORIGIN) return route.abort(); // nothing else may leave the browser

    const p = u.pathname;
    const ov = (options.overrides || {})[p];
    const battery = p === '/api/status' && options.battery ? { 'X-STR-Battery': options.battery } : {};
    if (ov) {
      if (ov.abort) return route.abort('connectionrefused');
      const isText = typeof ov.body === 'string';
      return route.fulfill({
        status: ov.status || 200,
        headers: battery,
        contentType: ov.contentType || (isText ? 'text/plain' : 'application/json'),
        body: isText ? ov.body : JSON.stringify(ov.body === undefined ? {} : ov.body),
      });
    }
    if (p === '/' || p === '/index.html') {
      // Same substitution the agent does (status_index.go): the speaker's
      // name becomes the page title.
      return route.fulfill({ status: 200, contentType: 'text/html; charset=utf-8', body: indexHTML.replace('<title>ST Reborn</title>', `<title>${PHONE.TITLE}</title>`) });
    }
    if (p === '/icon.png' || p === '/icon-large.png') return route.fulfill({ status: 200, contentType: 'image/png', body: iconPNG });
    if (p === '/manifest.webmanifest') return json({ name: PHONE.TITLE, icons: [] });
    if (p === '/share.json') return route.fulfill({ status: 404, body: '' }); // share card stays hidden

    if (p === '/api/status') {
      const pl = options.playing;
      const body = pl ? PHONE.statusXML(pl.name, pl.loc) : PHONE.STATUS_PLAYING;
      return route.fulfill({
        status: 200, contentType: 'application/xml',
        headers: { 'X-STR-Playing-Key': pl ? String(pl.key || '') : '2', ...battery },
        body: withKeyNotes(body, options.keyNotes),
      });
    }
    if (p === '/api/stream/title') return json({ title: 'The Demo Band - Morning Light' });
    if (p === '/api/presets') return json(options.row2 ? [...PHONE.PRESETS, ...PHONE.PRESETS_ROW2] : PHONE.PRESETS);
    if (p === '/api/box/name' && req.method() === 'PUT') return json({ status: 'ok', name: JSON.parse(req.postData()).name.replace('&', '+') });
    if (p === '/api/box/settings') return json(PHONE.SETTINGS);
    if (p === '/api/agent/version') return json(options.presetRows === false ? PHONE.VERSION_ONE_ROW : PHONE.VERSION);
    if (p === '/api/alarms') return json(PHONE.ALARMS);
    if (p === '/api/recent') return json(PHONE.RECENT);
    // The favourites, kept in options.favorites so a star set or taken off on
    // the page is there on its next read.
    if (p === '/api/favorites') {
      const favs = options.favorites || (options.favorites = PHONE.FAVORITES.slice());
      if (req.method() === 'POST') { options.favorites = [...favs, JSON.parse(req.postData() || '{}')]; return json({ ok: true, added: true }); }
      if (req.method() === 'DELETE') {
        const id = u.searchParams.get('id');
        options.favorites = favs.filter((f) => (f.stationuuid || `${f.name}|${f.url}`) !== id);
        return json({ ok: true, removed: 1 });
      }
      return json(favs);
    }
    // The household's saved songs (#2686), kept in options.savedSongs so a
    // test can seed it and read what the page saved or removed.
    if (p === '/api/saved-songs') {
      const list = options.savedSongs || (options.savedSongs = []);
      const m = req.method();
      if (m === 'GET') return json({ songs: list, removed: [], clearedAt: 0, max: 1000, warnAt: 900 });
      if (m === 'DELETE') {
        const id = u.searchParams.get('id');
        options.savedSongs = id ? list.filter((s) => s.id !== id) : [];
        return json({ ok: true, removed: 1 });
      }
      let song = { artist: 'The Demo Band', title: 'Morning Light', station: 'Best Of Rock.FM', source: 'radio' };
      if (u.searchParams.get('current') !== '1') {
        try { song = JSON.parse(req.postData() || '{}'); } catch (e) { song = {}; }
      }
      if (!song.title) return route.fulfill({ status: 422, contentType: 'application/json', body: JSON.stringify({ error: 'no-song-info' }) });
      const stored = { ...song, id: 'ph-' + (list.length + 1) + '-' + Date.now(), ts: Date.now(), speaker: PHONE.TITLE };
      options.savedSongs = [stored, ...list];
      return json({ ok: true, new: true, song: stored });
    }
    // Saved groups (#2777): seed options.savedGroups = { templates, live }.
    // collapsed: the group ended by itself, so a stop has nothing to do.
    if (p.startsWith('/api/groupkeys')) {
      const sg = options.savedGroups || (options.savedGroups = { templates: [], live: [] });
      if (req.method() === 'PUT' && !sg.fail) Object.assign(sg, JSON.parse(req.postData() || '{}'));
      if (req.method() === 'PUT' && sg.fail) return route.fulfill({ status: 500, body: 'refused' });
      if (req.method() !== 'POST') return json({ bindings: {}, ...sg });
      const body = JSON.parse(req.postData() || '{}');
      if (sg.fail) return json({ ok: false, error: 'form: refused', kind: 'form-refused' });
      if (p.endsWith('/run') && body.action === 'stop' && sg.collapsed) { sg.live = []; return json({ ok: true, outcome: 'unchanged' }); }
      if (p.endsWith('/run')) sg.live = body.action === 'start' ? [body.name] : [];
      else sg.templates = sg.templates.map((g) => (g.name === body.name ? { ...g, permanent: body.on } : g));
      return json({ ok: true, outcome: 'formed', templates: sg.templates });
    }
    if (p === '/api/peers') return json(PHONE.PEERS);
    if (p === '/api/wifi') return json(options.wifi || PHONE.WIFI);
    if (p === '/api/box/zone' && req.method() === 'DELETE' && options.stereo) return json(options.stereo.undo(u.search));
    if (p === '/api/box/zone/volume' && options.stereo?.zone) return json(options.stereo.zone);
    if (p === '/api/box/zone') return json({ ...PHONE.zoneDoc(options.grouped), ...(options.permanent ? { permanent: true } : {}) });
    if (p === '/api/box/zone/volume') return json({ ...PHONE.zoneVolume(options.grouped), ...(options.permanent && options.grouped ? { permanent: true } : {}) });
    if (p === '/api/box/sleep') return json({ active: false, minutes: 0 });
    if (p === '/api/box/start-volume') {
      return json(req.method() === 'POST' ? { ok: true } : { supported: true, volume: 30 });
    }
    if (p === '/api/box/max-volume') {
      return json(req.method() === 'POST' ? { ok: true } : { supported: true, volume: options.maxVolume || 0 });
    }
    // Library keys from track 1 (#2488): off until the page switches it.
    if (p === '/api/box/folder-keys-from-top') {
      if (req.method() === 'POST') {
        let on = false;
        try { on = JSON.parse(req.postData() || '{}').enabled === true; } catch (e) { on = false; }
        options.folderKeysFromTop = on;
        return json({ ok: true, enabled: on });
      }
      return json({ supported: true, enabled: options.folderKeysFromTop === true });
    }
    if (p === '/api/box/restart') {
      return json(req.method() === 'POST' ? { status: 'restarting', mode: 'speaker' } : { mode: 'speaker' });
    }
    if (p === '/api/queue') return json({ active: false });
    if (p === '/api/position') return json({});
    if (p === '/api/library/servers') return json(PHONE.LIB_SERVERS);
    if (p === '/api/box/mediaservers') return json([]);
    if (p === '/spotify/info') return json({});
    // Liked Songs (#2796): options.liked is what Spotify holds for the playing
    // song; undefined is a speaker that cannot say (and refuses a write).
    if (p === '/api/spotify/liked') {
      if (options.liked === undefined) return route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: 'x', reason: 'not-playing' }) });
      if (req.method() === 'POST') options.liked = JSON.parse(req.postData()).liked;
      return json({ ok: true, liked: options.liked });
    }
    // The mobile app beta switch (internal/webui/mobilebeta.go): off until a
    // test says otherwise with an override.
    if (p === '/api/mobile-beta') return json({ state: 'off' });
    unmocked.add(req.method() + ' ' + p);
    return json({});
  }

  return { handle, calls, unmocked, options };
}
