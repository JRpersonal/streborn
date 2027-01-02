# UI 2.0: the new desktop layout

The desktop app grew one feature at a time, and its eight tabs follow the
technical layers more than what people do with it. In discussion #1278
DrDBanner proposed a full concept that sorts it into listening, controlling
and setting up, without dropping a single function. This page records how we
reviewed that concept and what we changed, so the decisions live next to the
code. Progress is tracked in the UI 2.0 tracking issue (label `ui-2.0`).

The images below are design mockups with sample data, not screenshots of the
app.

## How it ships

The new layout is a new shell (sidebar, persistent player, settings structure)
around the existing view modules and the same state, so a feature added during
the transition lands in both layouts. It started as an opt-in preview (v1.3.0)
and is the default since v1.25.0, on the desktop and on the phone remote. The
classic layout stays selectable under Aa > Layout and is removed in a later
release.

- **Which layout** is stored as `str.ui2Preview`. Only the exact value `'0'`,
  which somebody who picked the classic layout has stored, keeps classic. A
  missing key, any other value or no storage at all gets the new layout.
- **On the phone** every speaker is its own origin with its own storage, so a
  link to another speaker carries the layout along as `#ui2` or `#classic`.
- **The note about the new look** is shown until one of its two buttons (keep,
  back to classic) was pressed, to somebody who used the app before and never
  picked a layout. "Used before" is `cachedBoxes` on the desktop (written on
  every speaker search) and `str.keyNotesSeen` on the phone (written after
  every status answer since v1.14) or a text size, theme or language picked
  there. A newcomer is marked as done on the first start
  (`str.ui2LookSeen`). On the phone the note can come up once per speaker
  address that is opened directly; opening a speaker from another one's list
  does not repeat it.

## Four rules for every view

1. **The speaker is always named.** Every action says which speaker it acts
   on. Where the visible words would only repeat the speaker the sidebar
   already shows, it is said in the button's accessible name and tooltip
   instead (the Library's "Play folder" and "Save to key", #1587).
2. **Honest feedback.** Sent is not arrived. Done only when the speaker has
   confirmed it.
3. **Errors where they happen.** A broken station reports in its row, an
   offline speaker in its card; no window-wide banner for a local problem.
4. **Nothing disappears.** Every current function has a fixed new place (see
   the mapping below).

## Navigation, current and new

| Today (8 tabs) | UI 2.0 |
|---|---|
| Listen to music | Radio |
| Library | Library |
| Recently played | Recently played |
| Spotify | Spotify |
| Multi-room | Sidebar speaker list (who plays along: `+` on a speaker, `−` to take it out), Speakers > Groups (stereo pairs, fixed groups) |
| Speaker settings | Speakers > Speaker settings (opens on the speaker you control; All speakers for the list) |
| Set up speaker | Speakers > Add speaker (wizard) |
| Wishes | Tab row, small at the far end; Help and info |

## What we take from the concept

- Sidebar plus a player that stays in place on every view (the navigation
  became a tab row above the page on 2 November, see below).
- Favorite and key are two named actions: saving a station is not assigning
  a hardware button.
- Technical details (codec, bitrate, stream address) live in the station
  details, not in the list.
- Group volume in the player, the individual levels in a compact panel
  opened from it (Levels).
- Restart, remove and reset sit in a separate maintenance context, confirmed,
  and the confirmation names the speaker.
- Help and info is one fixed place for help. Support is always on screen:
  the three donate buttons sit at the foot of the sidebar under "Support
  STR" on every view (Jens, 2026-11-02: the preview had hidden them in Help
  and info, while the classic layout keeps its rail). Since 2026-12-19 that
  is a card of its own with the cup, the rail's words and the three pills
  one under the other (side by side in a short sidebar, each as wide as its
  words), outside the box that scrolls, so no window or text size moves it
  below the fold (Jens: "the donate buttons got lost again"). Its first look,
  a warm frame and glow, shone far too brightly; the same day it became calm:
  the sidebar's own surface and a 1px hairline frame. Since 2026-12-20 the
  pills wear their providers' own colours in every theme, as in the donate
  dialog: GitHub's white Sponsor button with the pink heart, PayPal's gold
  with its two-blue wordmark, Ko-fi's coral with dark text (the theme-fitted
  tints of the day before read wrong). The same day the card itself went
  white in every theme, with dark words, a 1px grey frame, and a darker
  edge in the same hue on the PayPal and Ko-fi pills so their outline
  shows on white (#1077: the buttons were easier to use inside a white
  box, and the coral read badly on the dark sidebar); see
  `docs/screenshots/ui2-donate-white-card.png`. No glow. Never a banner, never a
  prompt in a success moment. One exception nobody is offered: five quick
  taps on the card's coffee cup (`src/donatecup.js`) tip it over and fold the
  card straight into one small line, the cup in colour and the card's words
  beside it in the sidebar's muted text, and one click (or Enter / Space) on
  that line brings the card back (Jens, 2026-12-19: one fold stage only,
  opening again with a single click; 2026-12-20: the cup alone was too
  little and should keep its colour, and a sixth or seventh click of the
  folding burst must not open it again, so only a click after a 1.5 s pause
  does; a card an older build folded reads as this line). The look is kept on that machine in the app's own
  settings (`app_donatecard.go`), so updates keep it.
- Every empty, loading, offline and error state explains what happened and
  what can be done next. Status is never shown by color alone.

## What we change, and why

- **Every speaker in the sidebar** (DrDBanner's proposal in the #1284
  discussion, adopted on 14 October). In the concept the speaker only
  appears in the player; keys, now playing and most settings belong to one
  speaker, so the speakers are the anchor of the whole window. One list
  answers both questions: which speaker you control (one click on its row)
  and who plays along (`+` on an idle speaker adds it to what's playing,
  `−` takes a member out again). Choosing a row and its `+` are two
  different clicks. A speaker that plays something else of its own gets a
  `+` too, but joining ends that music, so its `+` first opens a review in
  its own row that names what stops and what plays instead ("Kitchen stops
  Jazz24 and plays FluxFM"), with Add and Cancel (Escape cancels). A paused
  speaker gets the same review, worded for what it holds ("Kitchen ends its
  paused Jazz24 and plays FluxFM", Cancel leaves it paused), since joining
  ends a paused session just as silently; until 15 November it counted as
  idle. An idle speaker or one in standby joins at once, and so does one
  that plays or paused the very station the group plays. A stereo pair is one row,
  "Living room (stereo)", because it only plays as a whole. The playing group stays pinned on
  top (the one you control first when several play; with nothing playing,
  the speaker you control, so a group can be put together before Play);
  with many speakers the rest of the list scrolls on its own. Offline
  speakers are greyed and say "Offline"; Bose originals say "Ready for STR"
  and open the setup. This
  replaces the room switcher and the separate output popover of the first
  draft.
- **The sidebar belongs to the speakers, the navigation is a row of tabs
  above the page** (2 November 2026). Until then the sidebar stacked the
  speaker list and the navigation, each in its own scroll box: on Windows
  two scrollbars were always on screen, in the default 1240 x 740 window the
  menu was already cut off (Spotify half visible, Speakers hidden), and at
  the smallest 1000 x 600 only two entries showed. Now the sidebar holds the
  logo, the speaker section, "Support STR" with the three donate buttons
  side by side, and a foot with the text size (Aa) and the language in one
  row. The speaker section takes all the height left: the
  pinned group keeps its cap and scrolls on its own beyond it, the other
  speakers fill the rest and are the one scroll box (thin scrollbars, as in
  the main pane). The navigation is a tab row in its own grid row above the
  main pane, so the page scrolls below it and the tabs never scroll away:
  Radio, Library, Recently played, Spotify, Speakers (marked current on all
  four Speakers places), then Wishes and Help and info small and muted at
  the far end. The open tab has a 3 px accent underline and
  `aria-current="page"`; Left and Right move between the tabs. The row fits
  at 1000 px in English and German at the default text size and wraps onto a
  second line at a larger one, so no tab is ever cut off. The app's version
  line left the sidebar for Help and info, About; only while an app update
  waits and its notice was dismissed does one small line in the sidebar's
  foot say so, and pressing it brings the notice back.
- **A speaker's settings live on its page, Speakers > one speaker** (the
  open question "where do speaker settings live" from the concept). The page
  always shows the speaker you control: opening a speaker from the Speakers
  list makes it the controlled one, and choosing another row in the sidebar
  while the page is open moves the page with it. The sidebar row itself stays
  one click (choose) plus `+` / `−`; it gets no second settings button.
  Its six tabs hold every section of today's Speaker settings: Overview
  (STR and Bose firmware, update, network summary, phone remote, name,
  language, sources), Sound (volume, balance, bass, levels, resume on
  power-on, the Portable's battery chime, AirPlay optimisation,
  announcements), Display, Network (Wi-Fi, region, music libraries,
  Pandora and iHeartRadio), Keys and alarms (button repair, remote key map
  and key actions, copy keys, keys from an address, voice control) and
  Maintenance (identify, logs, support, restart, reset, remove STR, backup,
  SSH, other tools' changes). The checklist is `SPEAKER_SECTIONS` in
  `shell2/speakers/speaker.js`; every confirmation there names the speaker.
- **What the speaker's display shows has its own tab, Display** (6
  December 2026; it had hidden under Sound). It sits between Sound and
  Network and holds the clock on the display, the current track (and the
  time during playback), STR's messages, the splash and the notices on the
  display, and the games played on it (Blockfall and the others, #1173).
  Sound keeps what you hear. A speaker without a display (SoundTouch 10,
  Wireless Link Adapter, SA-4 and SA-5; `routes.js speakerTabs`) has no
  Display tab: its row stays at five, the clock's "not supported" note stays
  on Sound as in the classic layout, and a link to Display opens Sound
  there. The Wave keeps the tab, its segment display shows the clock. The
  tab asked for stays: Display open on one speaker shows Sound on a
  SoundTouch 10 and Display again on the next speaker that has one.
  Screenshots: `docs/screenshots/speaker-display-tab-ui2-light.png` and
  `-dark.png`.
- **Volume in the player.** While a group plays, the group volume takes the
  place of the speaker volume, and Levels opens the per-speaker sliders.
  Levels only sets levels; choosing speakers stays in the sidebar. The group
  slider carries its name ("Group volume") above it, the way Levels carries
  its word above the button, and a tooltip that it moves every speaker and
  keeps their levels: without the name it was taken for the speaker's own
  volume, and an owner looked for the group volume under Levels.
- **Favorites are app-wide**, not per speaker (open point P1 in the concept).
- **Stereo pairs and fixed groups are set up under Speakers**, not in the
  playback popover. Taking a speaker in or out of the current playback stays
  in the sidebar speaker list (`+` / `−`).
- **Action color with enough contrast.** White on the concept's `#0A84FF`
  reaches 3.6:1. Primary actions use `#1F6FB2` (5.3:1); STR blue `#6BD` stays
  the accent.
- **Platform-neutral shortcuts.** Most users are on Windows: Ctrl, not Cmd.
- **Quieter chrome** (10 November 2026). The frame was drawn with one strong
  border colour around everything: every card, button, tab row and list row
  had the 3:1 edge a text field needs. Now the neutral surfaces are layered
  and parted by hairlines (see the colour tokens), and the strong edge is
  left to what is told by its outline. In the same pass: the search field
  sits next to the Radio title (since 24 November on the Discover and
  Favorites row, right over the filters, #1587; since 4 December Favorites
  is a list button right of the field after Top list, in the current
  layout's order, and the Discover tab is gone, #2255); the six keys take one row, like the six
  buttons on the speaker (two rows of three in the smallest window or at a
  larger text size); the player has one round primary button, Play or Pause,
  with Stop and power as quiet round buttons beside it (their words stay as
  names and tooltips, the glyphs are drawn); the notices about every speaker
  or the computer are inline under the tabs instead of a band across the
  window, the speaker update one as a quiet tinted row; Overview shows one
  "About this speaker" card where Status, Speaker info and Network were
  three; and the donate buttons at the foot of the sidebar are neutral in
  colour, on screen as before, with the brand colours kept on Help and info.
  No control left and no flow changed.
- **A calmer Overview** (28 December 2026, discussion #1278). DrDBanner's
  screenshot showed six cards of equal weight, with ten rows of technical
  facts first and the two things one changes there, name and language, at the
  end. Now one card holds the software state (with its update), the name and
  the language, the phone card stands beside it, and firmware, device ID,
  network, USB stick and sources are in one closed fold, "Technical details",
  that says what is inside and stays open once opened. What needs the owner
  never goes into the fold: outdated Bose firmware with its guide, a stick
  still in the speaker and the open-SSH advice stay in the card. No control
  left. Screenshots `screenshots/speaker-overview-calm-ui2-dark.png`,
  `-light.png` and `-light-open.png`.
- **Hold a key to change it** (15 November 2026). A short press plays a key,
  as on the speaker. Holding it for about 0.7 s (a bar fills along its foot;
  with less motion asked for it stands full at once) opens the key's choices
  in one card under the keys, named with key and speaker: save what is
  playing, find a station, choose a favourite, rename, clear. An empty key has
  nothing to play and opens them on a short press. From the keyboard:
  Shift+Enter, the context-menu key or Shift+F10, said in the hint over the
  keys. Until then a 1.1 s hold saved what was playing straight onto the key,
  the only way to change a key from the grid and easy to do by accident; that
  save is now the first choice, and a hold never also plays. Save, rename and
  clear are done in the card, through the flows the key already had
  (`views/music/ui2keyedit.js`). "Find a station" and "Choose a favorite"
  open the one key editor instead, Speakers > the speaker > Keys and alarms
  (see "Assigning keys in one place" below), with that key chosen and the
  Radio source in front: the keyboard in the station search, or on the first
  favourite. Until 15 November they led to a station's "Put on key" on Radio,
  a second way to write a key from a choice. The classic layout keeps its
  hold-to-save. The hold itself was reversed on 25 November, see the next
  entry; the card and its choices stay.
- **Holding a key saves what is playing again** (25 November 2026,
  discussion #1077). Testers expected the hold to do what it does in the
  classic layout and on the speaker itself, and found the extra click on
  "Save what is playing" after a hold surprising. So a hold of 1.1 s (the
  classic hold time; the hold writes to the speaker, so it keeps the guard
  against a slow tap, the 0.7 s is gone) saves what is playing straight onto
  a key with a station, an empty key or a key left over from a reinstall,
  through the same path as the card's save, and the key's own line reports
  it. It never saves over the speaker's own key (a Deezer mix), and it needs
  something playing: otherwise the hold opens the key's choices, as before,
  so it always does something visible (`holdAction` in
  `views/music/ui2keyedit.js`). The card stays one gesture away: a right
  click (macOS Ctrl+click), and from the keyboard Shift+Enter, the
  context-menu key or Shift+F10; a short press on an empty key opens it too.
  The context menu only ever opens the card. A long touch fires that context
  menu at about 0.5 s in Chromium, before the hold time, so on a touch screen
  a long touch opens the card rather than saving. A hold that fired never
  also plays, and a hold whose key the status poll redrew under it is
  dropped instead of saving.
- **A calmer Radio page** (5 December 2026, discussion #2272). The line over
  the keys on how they work (the six buttons on top of the speaker, hold to
  save, right-click or Shift+Enter to change) was onboarding, said on every
  visit. It moved to Help and info as a short section, "The keys on your
  speaker"; the key tiles keep it as their description for a screen reader.
  Transfer and Print stickers, both done now and then, are the two entries
  of one "More key actions" menu button right beside the keys heading
  (`views/music/keysmenu.js`), in the classic layout too, under the keys.
  Since 7 December the preview has that menu on Speakers > Keys and alarms,
  see "Copying keys and printing stickers sit with the keys" below.
  And the heading names a stereo pair by the pair's name even when the pair
  half was chosen before the first zone round (the keys are drawn again
  once the round says it is a pair).
- **Quiet low-priority controls (2026-12-06).** "More controls" in the
  player bar is a round icon button (three dots) whose words are its name
  and tooltip, so it no longer takes more of the bar than play itself. In
  the speaker list the state and the chips ("Update", "No internet") always
  stand on their own line under the name, in one column, instead of sitting
  beside a short name and under a long one.
- **A group is one thing in the sidebar (2026-12-06, discussion #2296).**
  Inside a group that plays together no row repeats "Playing" (the heading
  "Playing together (n)" says it); everywhere else a playing row shows the
  classic layout's small green speaker after its name instead of the word.
  Both keep "Playing" in the row's accessible name. The whole card of a
  group you control wears the selected tint, and the speaker whose keys you
  see keeps its accent bar (outlined as well in the contrast theme).
- **The radio filters open from a button (2026-12-06, discussion #1587).**
  The search row keeps the field and its lists. Country, language, sort,
  bitrate, the two checkboxes and the genre chips moved into one panel
  under the row, opened by a funnel button right of the field
  (`views/music/filterpanel.js`, in the classic layout too). The button
  counts the filters that are set (a country, a language, also the one the
  app picks from its own language, a genre, a minimum bitrate, an unticked
  checkbox), in a badge and in its name ("Search filters, 2 active"), and
  "Reset filters" in the panel puts them back; sort hides no station, so it
  is neither counted nor reset.
  It is an inline disclosure, not a dialog: opening it puts the keyboard on
  the first filter, Escape gives it back to the button, and opening
  Favorites closes it. Without the Stream source and Filters row and the
  genre chips, "Station missing?" sits right under the search row, so the
  page fits the 1240 x 720 window of a 13" or 14" MacBook with the dock at
  the bottom.
- **Favourites move like a list you can feel (2026-12-07, discussion
  #2278).** A click anywhere on a favourite's row that is not one of its
  buttons selects it (tinted, an accent bar at its start, `aria-current`)
  and puts the keyboard on its drag handle; a click on a row plays nothing,
  Play stays its own button. Up and Down then move it one place, Home and
  End to the ends, it stays selected wherever it goes, and the polite live
  region under the list says "Rush Radio is now at position 3 of 12". Up on
  the first and Down on the last move nothing. The arrows only move a row
  from its handle, so the search field and the row's buttons keep their own
  keys, and the handle stays the row's one extra Tab stop. While a row is
  dragged by its handle, the rows between its old place and the pointer
  slide aside and an empty gap as tall as the row opens where it will land;
  after a drop or a key press the neighbours glide to their new places. With
  less motion asked for, the gap opens and the rows stand at once
  (`views/music/ui2radio.js wireReorder`, the model in `ui2stations.js`).
  The classic layout keeps its own up and down buttons.
  Follow-up (2026-12-10): in the macOS app (WebKit) every arrow threw the
  main pane back to its top, and the gap had a dashed frame that read as a
  rendering fault. A move by the keys now keeps the page where it was and
  scrolls only as far as the moved row needs to stay whole in sight
  (`revealScroll`); every key the list acts on is taken from the page
  (`reorderKeyAction`), and the gap is empty. `E2E_WEBKIT=1` runs the
  reorder spec in WebKit too.
- **Copying keys and printing stickers sit with the keys (2026-12-07,
  discussion #2350).** On Radio the "More key actions" menu (Transfer, Print
  stickers) was found only by those who play radio; who mostly listens to
  the Library looked for it where a speaker's keys are set up. The preview
  now shows the menu right beside the "Keys of Living room" heading of the key
  editor on Speakers > the speaker > Keys and alarms, and no longer on Radio
  (moved, not doubled: one place for the keys' occasional jobs). It is the
  same menu node with the same entries, handlers and keyboard
  (`placeKeyActions` in `shell2/speakers/keyeditor.js` moves it there; its
  classic row under the Radio keys stays hidden in the preview), so the
  copy dialog, the review before a copy and the sticker sheet work as
  before. The copy's source is the page's speaker, which is always the
  speaker you control. The Transfer result line and the review open under
  that heading; leaving Keys and alarms (another tab of the speaker or
  another view) closes an open review, which copies nothing. The classic
  layout keeps the menu under its Radio keys. The one-time "New: print
  stickers" hint under the Radio keys is unchanged.
- **Music services shows one service at a time (2026-12-06).** Spotify
  filled the page and many never scrolled down to Deezer, Pandora &
  iHeartRadio and SiriusXM. A row of tabs under the title now has one tab
  per service with its name, the Beta pill where the section has one, and a
  word or two on where it stands ("Logged in", "Not connected", "US only"),
  taken from the read the section makes for its heading line anyway; only
  the chosen service's section shows (`views/mstabs.js`, in the classic
  layout too). The view opens on the tab chosen in this session, else on the
  first service the selected speaker uses, else the first that needs a look,
  else Spotify (`musicservices.js defaultService`); it waits for those reads
  and never jumps away from a panel that has the keyboard. Links that lead
  to one service open its tab: the player's "Show in" button for Spotify, the
  line in a speaker's settings for Pandora & iHeartRadio, the radio fold's
  link for SiriusXM (`openMusicService`). The ARIA tabs pattern with arrow
  keys, Home and End; the tabs wrap at the 1000 px window. Every speaker
  name on the page is the one the sidebar shows, never "str-" and an address.
- **Power sits apart from the music (2026-12-06).** The power button left
  the transport, where it was round and outlined like Play, Pause and Stop
  and read as one more music control. It is a small quiet icon button at the
  right end of the player bar now, after the volume (and after Levels while
  grouped) past a thin divider, in the look of "More controls": a muted
  glyph while the speaker is off, the accent glyph on a tinted disc while it
  is on, an edge in the contrast theme. Its name, tooltip, state and call
  are unchanged, and the keyboard reaches it last in the bar, after the
  transport and the volume. In a narrow bar (a larger text size) it ends the
  volume row, under More.
- **Speakers opens on the speaker you control, in three tabs (2026-12-06).**
  After choosing a speaker in the sidebar, Speakers showed the list of every
  speaker first, and its settings were one more click away. The area now
  has the row of tabs Music services has (`tabrow.js`, one look and one
  keyboard for both): Speaker settings (its second line names the speaker
  you control), Groups ("Active: 2", or "Saved: 2" for fixed groups that
  are not formed right now) and Add speaker (the wizard). Speakers opens on
  the first; without a speaker to control (none found yet, only Bose
  originals) it opens the list. The list of every speaker is still there,
  nothing of it moved or went away: "All speakers" at the end of the title
  line opens it, with the count of speakers due an update on the button, and
  the settings tab stays selected while it is open, since that is where
  another speaker's settings are chosen. So "Update every speaker", "Search
  again", "Check" and "Remove from list" on a speaker that does not answer,
  "Set up STR" on a Bose original and the settings of each half of a stereo
  pair are where they were, one click further from the entry; offline and
  attention states also stay in the sidebar rows, and their "What to try"
  link still opens the list on that speaker's card. The ARIA tabs pattern:
  Left, Right, Home and End open a place at once (through the setup
  wizard's question while an install runs), one Tab stop in the row; the
  tabs wrap at the 1000 px window.
- **Key tiles use their room, and Radio is one column wide (2026-12-06).**
  A key tile showed a 32 px picture and a 14 px name and left most of a
  300 px tile empty. The picture and the name now size with the grid
  (`views/music/ui2radio.css`, container queries on `#presets`): 48 px and
  16 px in the default window, 56 px and 18 px in full screen, 40 px and
  14 px in a grid under 560 px (the smallest window at the largest text
  size), the line under the name (bitrate, account, "from" server) 12 to
  13 px. "Key n", rename and clear stay small; the picture keeps its square,
  frame and crop (#2229), the name its two lines. The keys also stopped at
  1120 px while the search row went on to the content column's end, so in
  full screen the two blocks ended at different places; now the keys, the
  search row, "Station missing?" and the list share the column's width at
  every window size, still three keys a row. The classic layout is
  unchanged.
- **The station's name on a key is one step smaller (#2361, 2026-12-07).**
  At 16 px a long name ("- TOP 100 - DJ Charts - / - REMIX DEEJAY Radio")
  broke after 15 characters in the smallest window and after 12 at Large,
  where the classic tile fit about 23. A step by the grid's width also
  fought the text size: the text size zooms the body, which narrows the grid
  in CSS pixels, so Extra large fell back a step and came out smaller than
  Large (18.2 vs 18.4 px on screen at 1000 px) or equal (20.8 vs 20.7 px at
  1920 px). The name is now 14 px, semibold, and 16 px from a 1440 px
  window on; that step goes by the window (a media query), which the zoom
  leaves alone, so Normal, Large and Extra large always stand 1 : 1.15 :
  1.30 on screen and Large shows the name the size Normal had. The picture
  and the lines under the name still follow the grid. The grid's narrow
  step (40 px picture, 8 px gap to the name) now starts under 760 px of
  grid instead of 560 px, so it covers the smallest window (a 696 px grid)
  and not only its Extra large: the name gets 153 px instead of 141 px
  there. That made the difference on Linux, whose Arial-wide font needs
  about 143 px for "- TOP 100 - DJ Charts" and broke after "DJ" with the
  48 px picture. Line 1 of that name at Normal: 15 to 24 characters at
  1000 px (Windows and Linux), 28 to 34 at 1240 px; at 1440 px it is 34 at
  16 px.
- **Searching for speakers sits with the speakers (2026-12-06).** The round
  arrow "Search speakers again" stood next to the Radio title, although it
  searches the network for speakers and has nothing to do with stations. In
  the preview it is a small icon button at the end of the logo's row, right
  over the speaker list, with its words as name and tooltip (the classic
  layout keeps the arrow by its title). The logo's row had room to spare and
  the list has none: a row of its own under the list cost two speakers in
  the default window (`screenshots/ui2-check.mjs` wants nine of ten). It is
  the Search again of the empty states (`stateSearchAgain`): one search at a
  time, the same busy state on every copy, and like the old arrow it also
  asks again whether a newer app exists (#597). While it runs, the arrow
  turns in eased turns on a tinted disc, `aria-busy` is on the button and
  the list, and the live region says "Searching for speakers..." and then
  "Speakers found: 4."; a search that answers at once still shows for
  600 ms, so nothing flashes. When it ends, the arrow finishes the turn it
  is in and comes to rest instead of snapping back. With reduced motion the
  arrow stands still, dimmed, on its tinted disc. Nothing moves while it
  searches. `shell2/sidetools.js`; screenshot
  `screenshots/ui2-sidebar-rescan-busy.png`.
- **What you control stands apart from the other speakers (2026-12-06).**
  The pinned block ("You control", "Playing together (n)", "Grouped") is a
  panel of its own: the card colour, a hairline edge, rounded corners and a
  little shadow. The other speakers follow under their own heading, "Other
  speakers", whose divider runs on from its words to the edge (one line of
  height for both, so the sidebar still shows nine of ten speakers). The
  rows inside the panel keep the inset they had, so names lose no room
  (#2326); the group frame, its tint (#2296),
  "Fixed group" on the frame's line, the Wi-Fi column and the row's
  Play/Pause are unchanged. Without a pinned block (no speaker to control)
  the list has no heading, since there is nothing to be "other" than.
  Screenshots `screenshots/ui2-sidebar-apart-dark.png` and `-light.png`.
- **Update all speakers is in sight (2026-12-06).** Since Speakers opens on
  one speaker's settings, "Update every speaker" waited behind "All
  speakers". While speakers are behind, "Update all speakers" with "7 need
  an update" ("1 needs an update") now also stands in the Speakers head
  before "All speakers", and in the sidebar under the speaker list; the list
  keeps its own. All three count the same speakers (STR speakers that
  answer, as the update itself does), use the same words, are
  the blue gradient button of "Update now" (`.btn-primary`), and run the
  classic update-all path with its pre-scan, notes and confirmation. Hidden
  when nothing is behind; while an update runs they say so and do not start
  another. The Overview's "Update all (7)" reads "Update all speakers (7)".
  `shell2/updateall.js`; screenshots
  `screenshots/ui2-speakers-head-update-all-*.png` (dark and light).
- **No Update all speakers in the sidebar (2026-12-13, discussion #1587).**
  The sidebar's copy repeated the speaker update card at the top, the
  Update badge on every speaker row and the count on the Speakers tab, and
  its big blue button dominated the sidebar. It is gone, also before "Later".
  Update all speakers stays in the Speakers head and at the foot of All
  speakers; the update card comes back at the next app start. Screenshots
  `screenshots/ui2-sidebar-no-update-all-*.png` (dark and light).
- **The short window (2026-12-13, discussion #2513).** The window can be
  made as short as the speaker list, the six keys and the player: 568 px
  with its title bar (`windowsize.go` minWindowH, it was 600), a 536 px
  page, enough for both rows of keys also where the tab row wraps to two
  lines at 1000 px (Linux fonts) and for three stacked notices. The main pane and the sidebar's speaker list scroll on their own
  above the player, which stays at the foot. Between the logo's row and the
  sidebar's foot, the speakers sit in a box (`.ui2-side-body`) that
  scrolls only when they do not fit (Extra large text in the shortest
  window): the speaker section keeps three rows' height. Support STR, Aa
  and the language stay put outside it (since 2026-12-19; before, Support
  STR shared that box and moved below the fold).
  Screenshots `screenshots/ui2-short-window-top.png` and
  `ui2-short-window-scrolled.png`; `e2e/specs/desktop-ui2-short-window.spec.mjs`.

## What we add

- **Firmware check in the setup wizard.** A speaker below firmware 27.0.6 is
  updated in place before STR is installed (docs/FIRMWARE-UPDATE.md).
- **STR's real speaker states** in one status pill used everywhere: playing,
  update ready, standby, starting up, offline, stereo pair, Bose original
  (set up STR).
- **One place for updates**, for the app and every speaker, matching the
  speaker self-update from the phone (docs/SELF-UPDATE.md).
- **Spotify with keys** (27 December 2026): the Spotify view says in two or
  three steps how a playlist gets onto a key: start it in the Spotify app on
  the entry ending in (STR), hold a key, and for keys 11, 22 … 66 tap and hold.
  While Spotify plays, one line names it, links its page and leads to the keys
  on Radio. The card used to have a key picker of its own, a second way to do
  what the keys do (`views/spotifyui2.js`).
- **Spotify accounts, one row per account** (27 December 2026). Whoever opens
  the card wants to know which accounts can play and which cannot, not which
  speaker is "signed in" and which has a "login saved". Each row says the
  plan, whether the account can play and why not (Free, refused by Spotify,
  nobody signed in with it), and on which speakers it is missing. The ones
  that cannot play come last. Accounts are merged by id, never by name, and
  the id stays off the screen. A speaker that is off or did not answer is
  "not checked", never "missing". The x removes an account from every speaker
  that has it, after a question that names them. The copy stands out only
  while an account is missing somewhere, names those speakers and says what
  it is good for; with nothing to copy it is not there
  (`views/spotifyaccountsmodel.js`).
- **Play/Pause on every playing row of the sidebar** (15 November 2026).
  A single speaker, a group's master and a stereo pair that play (or are
  paused) carry their own round Play/Pause over the speaker's drawing
  (below), shown on hover and on keyboard focus and always on a touch
  screen. It pauses or resumes that row's music and does not change the speaker you control: choosing
  stays the click on the name. A group is paused through its master, so a
  member's row has none; the master's says it pauses the speakers playing
  along too. The button waits for the speaker before it says done, and a
  refusal is a note in its own row. It waits for the binding as long as the
  binding itself may take (Resume up to 15 s, #830), counts the confirm
  window from its answer, and confirms a pause only from a play-state read
  that worked. A stereo pair whose master is offline has no button: the
  other half does not own the pair's transport. `shell2/sessionplay.js`.
- **The row's Play/Pause lies over the speaker's drawing** (6 December 2026).
  It used to take a column of its own beside the name, and a speaker playing
  on its own beside the group showed Play/Pause and "+", which left about
  70 px of the 256 px sidebar for the name: "Badezimmer" and "Schlafzimmer"
  broke. Now the drawing gives way while the button shows (hover, keyboard
  focus, a press that waits, always on a touch screen), so there is never a
  picture under a picture, and the name has the full width. It stays a
  separate button beside the pick, never inside it, so Tab still goes name,
  Play/Pause, "+" and Right and Left walk the row. Its target is at least
  40 x 40 px: from 6 px into the row (clear of the selected row's 4 px accent
  bar) to where the name's words start, a stereo pair's two drawings
  included, and its focus ring is drawn inside. Taken out of the flow, it
  moves nothing when it comes or goes. Its glyph sits on the drawing's
  middle, which is beside the name's first line: in the middle of a one-line
  row, near the top when the name wraps (that depends on the system's font)
  or a state line ("Update") stands under it. The app measures that after
  each repaint and resize (`alignRowTransport`). `shell2/speakers.js`,
  `shell2/shell2.css`, `shell2/mount.js`.
- **Back to where it plays from.** Next to the player's title a small button
  names the tab the music comes from (Radio, Library or Spotify) and opens
  it; a music-library folder opens at that folder, under its trail. Inputs
  without a tab of their own (Bluetooth, AUX, TV, AirPlay) get no button
  (`shell2/gotosource.js`). In a window under about 1300px (2 December 2026,
  #1587) the title has a line of its own across the Now Playing column, and
  "playing", the key, the bitrate or time and this button share the line
  under it; wider windows keep the one line.
- **From the player to Spotify** (27 December 2026). While Spotify plays, a
  click on the cover opens the album's page on open.spotify.com, and the
  playlist, album or artist in the title is a link to its page. The agent
  reports `trackUri` and `albumUri` in `/spotify/info`; without them the cover
  leads to the album being played, else to the song, else nowhere, and only a
  linked cover has the link cursor, a name and a place in the Tab order
  (`spotifylinks.js`, `nowcover.js`). The bar is no taller for it.
- **Assigning keys in one place** (15 November 2026). Keys and alarms opens
  with the speaker's keys (both rows where the speaker keeps a second one)
  next to a source browser: Radio (favourites and a station search), Library
  (folder by folder: a folder or a song) and Spotify (the playlists, albums
  and artists the speaker played lately). One key is chosen, the first empty
  one to start with, and the hint says what a save would replace; coming from
  a Radio key's choices, that key is chosen (`openSpeakers('speaker', { key })`,
  `aimKeyEditor`). "Put
  what's playing on key N" keeps every source the speaker agent can keep
  (`POST /api/box/save-playing`; Spotify, Pandora and iHeartRadio through
  their own saves). The outcome stays in the editor's own line: done only
  after the read-back, "already on key 2" with "Move it to key N" right
  there instead of a dialog, and a refusal in plain words
  (`shell2/speakers/keyeditor.js`).
- **A key's webhook in the key editor** (6 December 2026). Next to Radio,
  Library and Spotify the key editor has a fourth tab, Webhook: the web
  request a key sends when it is pressed, for example to Home Assistant
  (Jens asked why it lived only in the expert section). For keys 1 to 6,
  the ones the agent's webhook document knows (a key pressed twice says so
  and has no form): on or off, the address, GET or POST, the body (by default
  `{"key":"preset3","speaker":"<device id>"}`, the same the Home Assistant
  integration sends), in addition to the key's music or instead of it (the
  remote key map's words), Test (the speaker sends it once) and Save. A save
  reads the whole document fresh, changes this key's entry and writes it back,
  so the other keys, the thumbs entry and what an integration put there stay;
  done only when the read-back shows the entry. A key that sends a request
  says "Webhook" on its tile. A Wake-on-LAN or UDP entry, and the keys that
  are no preset key (AUX, Power, Back, Forward, Play/Pause, the thumbs), stay
  in the remote key map below, which the tab links to; the map links back
  with "Open in the key editor". The map's own save now writes only the
  entries changed in its form into a fresh read too (`mergeWebhookEdits`),
  so it no longer undoes a save made in the editor or by Home Assistant
  meanwhile. The classic layout has no key editor and keeps the map as it
  was (`shell2/speakers/keywebhook.js`; screenshots
  `docs/screenshots/ui2-key-webhook-{light,dark}.png`).
- **"Blocked" on a Spotify key that stays silent** (7 December 2026, #2353).
  A Spotify key whose account Spotify blocks on that speaker wears a muted
  red "Blocked" pill in its head, beside rename and clear, so the tile keeps
  its height; in the key editor it sits next to the key's number. Its
  tooltip (hover, keyboard focus, a tap) says why and what helps: audio
  refused, ask Spotify support with "Copy a message for Spotify" under Music
  services; login rejected, tap the speaker's (STR) entry once with that
  account; free account, Spotify on (STR) needs Premium; and that the key can
  hold something else. Only keys that really stay silent get it: the agent's
  `/spotify/info` `blockedAccounts` says per account whether its keys play
  anyway with another account the speaker knows to work (`keysPlay`, the
  recall's own choice in `keyaccount.go`), except a Liked Songs key, which
  never falls back. A key saved without an account is judged by the account
  logged in now, the one that plays it; with nobody logged in it gets no
  badge, and neither does any key of an agent without the list. No new
  polling: the app notes every `/spotify/info` answer it already reads and
  asks once more only for a speaker whose keys are drawn, that holds a
  Spotify key and said nothing for five minutes (`spotifykeyblock.js`,
  `views/music/keyblocks.js`, `keyblocktip.js`). The classic layout's key
  tiles show the same badge.
- **The sleep timer in the app** (6 December 2026). Jens: next to the alarm
  clock he expected the sleep timer too, and the app could only put it on a
  remote key. Keys and alarms now has a Sleep timer card right under the
  alarms (in the classic layout inside the Alarm clock group): 15, 30, 45, 60
  or 90 minutes (the phone page's 15, 30 and 60 included), "Whole group"
  while the speaker plays in a group, Start, and while it runs "Switches off
  in 23 min" with Cancel timer. It says that the music fades out over the
  last two minutes (the agent's fade, `sleepfade.go`). The player's More
  menu has the same times under the queue and the inputs: one press starts
  it, the pressed time and the minutes left show, Cancel timer stops it. It
  is the agent's timer (`GET/POST /api/box/sleep`), so the phone page, the
  key and the speaker's display show the same one. The app reads it when the
  card is drawn, when More opens and after a press, never on a timer: the
  answer is a deadline and the minutes are counted down in the app. An
  agent without the timer gets "Update the speaker first" in the card and no
  block in More (`views/settings/sleeptimer.js`, `sleeptimermodel.js`,
  `shell2/sleepmore.js`; screenshots
  `docs/screenshots/ui2-sleep-timer-{light,dark}.png` and
  `ui2-sleep-timer-more-{light,dark}.png`).
- **Finding a speaker in the sidebar** (15 November 2026). Once the list has
  more than ten rows (ten fit the default window whole), a search field
  sits above it. It narrows the other
  speakers by name (a stereo pair also by the name of either half), model and
  what they play (the source, named in the app's language and in English, and
  the station, from the every-speaker poll); the pinned group stays as it
  is, since it is what the player controls. Escape clears it, in the field and on a row, and
  a search that finds nothing says so inline in the list, with a button to
  clear it. The code is `shell2/spksearch.js`.
- **Wishes stay visible**, small and muted at the far end of the tab row,
  next to Help and info. The Ideas vote is the backlog.
- **Three themes:** dark, light and high contrast; only color tokens change.
- **The phone remote follows the same structure:** the speaker list on top,
  then Listen, Find, Speakers, More.

## Color tokens

As defined in `desktop-app/frontend/src/shell2/shell2.css`; the contrast of
every pairing is checked by `shell2/tokens.test.js`.

| Token | Dark | Light | High contrast |
|---|---|---|---|
| `--u-bg` | `#131417` | `#FFFFFF` | `#000000` |
| `--u-sidebar` | `#17181C` | `#F7F7F9` | `#000000` |
| `--u-surface` | `#1D1F24` | `#F3F4F6` | `#0A0A0A` |
| `--u-raised` | `#262930` | `#E8E9ED` | `#1A1A1A` |
| `--u-raised-edge` | `#262930` | `#E8E9ED` | `#FFFFFF` |
| `--u-hairline` | `#2E3138` | `#DDDFE4` | `#FFFFFF` |
| `--u-tint` | `#16222F` | `#E6F0F8` | `#001F3D` |
| `--u-selected` | `#203955` | `#DCEAF6` | `#003A70` |
| `--u-action` | `#1F6FB2` | `#1769AA` | `#4FC3FF` |
| `--u-on-action` | `#FFFFFF` | `#FFFFFF` | `#000000` |
| `--u-accent` | `#66BBDD` | `#1769AA` | `#7FD8FF` |
| `--u-text` | `#ECEDF0` | `#16181D` | `#FFFFFF` |
| `--u-muted` | `#A9ADB6` | `#565B66` | `#E0E0E0` |
| `--u-border` | `#6E727C` | `#767B85` | `#FFFFFF` |
| `--u-ok` | `#5CC98A` | `#1A6B3C` | `#7CFFB2` |
| `--u-warn` | `#E8B84A` | `#8A5A00` | `#FFD54A` |
| `--u-danger` | `#FF7A6E` | `#B3261E` | `#FF8A80` |
| `--u-danger-fill` | `#CC3328` | `#B3261E` | `#FF8A80` |
| `--u-on-danger` | `#FFFFFF` | `#FFFFFF` | `#000000` |
| `--u-focus` | `#66BBDD` | `#1769AA` | `#FFFFFF` |

The neutral surfaces are four layers, each a step apart: the page
(`--u-bg`), the sidebar and the player (`--u-sidebar`), a card
(`--u-surface`) and the fill of a quiet control (`--u-raised`).
`--u-hairline` parts them: a card's edge, a divider, the line under the
tabs. It is decoration and deliberately below 3:1 in the dark and the light
theme, so it is never the only edge of something you type into or tell by its
outline: text fields and selects keep `--u-border` (3:1). A quiet button is
told by its words on `--u-raised`; `--u-raised-edge` is its outline, the
fill's own colour in the dark and the light theme and a real line in the
contrast theme. `--u-tint` is the accent-tinted ground of an inline notice
(the speaker update notice under the tabs).

`--u-on-action` is the label on a button filled with `--u-action`.
`--u-danger` is the danger colour as text and as an edge; a danger button is
filled with `--u-danger-fill` and labelled in `--u-on-danger`.

The sidebar speaker list adds no colour token, only one size: `--u-spk-row`
(one row). A pinned group shows every member, framed in `--u-ok`, or in
`--u-accent` with the quiet words "Fixed group" (`--u-muted`, the lock beside
them) when it is a fixed one, and its heading counts the speakers. In that frame the
speaker that leads the group, fixed or not, wears the Multi-Room page's crown
(in `--u-accent`) after its name ("Main speaker"), as on the phone page. The
main speaker of a fixed group wears it also while the group is idle and nothing
frames it (#2357): a fixed group forms when its main speaker plays, so the list
says which one that is before anything plays. There its words are "Main speaker
of a fixed group with ...". The words are the crown's tooltip, shown on a tap
too, and part of the row's accessible name. The crown is 3 px larger
than the text beside it, in the accent wherever it stands. "Fixed group" is
never an outlined pill (`.u-pill--plain`): it says what the group is and is no
button (#2796).

In the sidebar it is one where the main speaker can change it
(`permanentToggle` in its zone answer): a quiet outlined button with a lock on
a line of its own inside the frame (`shell2/grouplock.js`), open with "Group" for a group put together for
now, closed with "Fixed group". A press turns one into the other, shows it at
once and everywhere, and a note under the group says what that means and offers
Undo for 12 seconds; a failure takes the lock back and says why. A fixed group
that plays with guests on top (`permanentWithGuests`) is closed too. A main
speaker on a release from before v1.28.1, which this app can update, has the
same lock: a press changes nothing, and the note says that the speaker needs an
update first, with a button that opens its update (it starts none). An
unreachable main speaker, one that has not answered, or one whose version says
nothing gets the quiet words on the frame's line instead, never a button that
does nothing. The other speakers take all the height the
sidebar has left and are its one scroll box.
An offline speaker is greyed with `--u-muted`, never with opacity, so its
name keeps 4.5:1.

Targets at least 40 px high (`--u-target`), the system UI font (`--u-font`).
Contrast, keyboard focus, screen reader names and enlarged text are
acceptance criteria for every phase.

## Size tokens

The same in all three themes, defined next to the colours on `html.ui2`.
The UI 2.0 stylesheets (`shell2/**/*.css` and `views/music/ui2radio.css`)
take `padding`, `margin`, `gap`, `inset` and `font-size` from these tokens
wherever the value is one of the steps. One-off values (2 px, 6 px, 10 px,
borders, widths and heights) stay literal.

Spacing, on a 4 px base with 8 px as the grid:

| Token | Value |
|---|---|
| `--u-space-1` | 4 px |
| `--u-space-2` | 8 px |
| `--u-space-3` | 12 px |
| `--u-space-4` | 16 px |
| `--u-space-5` | 24 px |
| `--u-space-6` | 32 px |

`--u-space` (8 px) is the grid unit itself and the same as `--u-space-2`.

Type scale. It covers exactly the sizes the preview used when the tokens
were introduced, so introducing them changed no pixel. The three `-plus`
steps sit between two main steps and are the ones a later pass can fold
into a neighbour:

| Token | Value |
|---|---|
| `--u-fs-xs` | 12 px |
| `--u-fs-sm` | 13 px |
| `--u-fs-md` | 14 px (the body size) |
| `--u-fs-md-plus` | 15 px |
| `--u-fs-lg` | 16 px |
| `--u-fs-lg-plus` | 17 px |
| `--u-fs-xl` | 18 px |
| `--u-fs-2xl` | 20 px |
| `--u-fs-2xl-plus` | 22 px |
| `--u-fs-3xl` | 24 px |

Font weights: `--u-fw-regular` (400), `--u-fw-semibold` (600) and
`--u-fw-bold` (700).

Radii: `--u-radius` (8 px) for buttons, rows and fields,
`--u-radius-card` (10 px) for cards, key tiles and the inline notice,
`--u-radius-pill` (12 px) for the status pill, badges and state chips.
Round marks and the player's transport buttons use `50%`.

Focus: `--u-focus-ring` (`2px solid var(--u-focus)`) is the outline of every
keyboard focus in the preview, set off from the control by
`--u-focus-offset` (2 px) unless a control draws its ring inside its own
box.

## Phases

1. Tokens and components; the shell with the speaker sidebar (every
   speaker, `+` to play along, the playing group pinned) and the
   persistent player with group volume and per-speaker levels.
2. Radio, Library, Recently played, Spotify.
3. Speakers: list, one speaker, groups and stereo pairs.
4. Setup wizard with the firmware check.
5. States, Help and info, the phone remote.
6. Default for everyone; the old layout is removed.

Each phase ships with screenshots, the vitest suite green and every string in
all bundles. The preview is also checked in a browser against simulated
speakers in CI (`desktop-app/frontend/screenshots/ui2-check.mjs`).

Decided for later: the update banner gets its UI 2.0 styling in phase 5, and
a setting that fails on a speaker's page then shows its error in its own
section instead of a toast across the window.

## Mockups

The Radio and Output mockups predate the sidebar decision on #1284: the
room switcher and the output popover they show are replaced by the sidebar
speaker list and Levels in the player.

Radio with the room switcher, keys and player:

![Radio](design/ui-2.0/radio.png)

Output: who plays along, with individual levels:

![Output](design/ui-2.0/output.png)

Speakers, one selected:

![Speakers](design/ui-2.0/speakers.png)

Setup wizard, check step with the firmware update:

![Setup](design/ui-2.0/setup.png)

Tokens, components and states:

![Components](design/ui-2.0/components.png)

Phone remote:

![Phone](design/ui-2.0/phone.png)

## Little height (2026-12-27)

A 14-inch laptop at 150 % with Extra large text left no whole speaker and no
whole key on screen. The frame (`.ui2-shell`, container `ui2shell`, so the text
size counts in) gets low below 560 px: low tabs, view headings for screen
readers only, a one-row player, Support STR in one row with all three buttons,
and in the speakers area the places beside "All speakers". In the setup wizard
the steps become one low row. At every size the wizard's button row sticks to
the lower edge of the page. The app window also maximises itself once when it
covers nearly the whole screen anyway (`windowsize.go`, `maximiseOnce`).

The USB stick is the last way in the wizard: the check offers it only when the
network install cannot go on, the install step shows its section only after a
failure (`stickInCheck`, `stickInInstall`), and the last page says to take a
stick out that STR has read. `desktop-small-window.spec.mjs` covers this.
