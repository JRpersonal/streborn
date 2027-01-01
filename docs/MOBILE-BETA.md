# Testing the ST Reborn app (beta)

STR's own app for iPhone and Android finds your speakers on its own and opens
their remote, with presets, groups and Spotify, like the phone page in your
browser, but as a real app. Before it goes into the App Store and Google Play,
it runs as a public beta. This page says how to join, what to look out for and
how to report a bug.

The current links are on **[st-reborn.de/app](https://st-reborn.de/app)**.
The ST Reborn desktop app shows them in its own tab
"📱 App (Beta)", with a QR code for each, and the phone page of every speaker
shows them under More.

## Before you start

- Your speakers need **STR 1.17 or newer**. Start the update in the app under
  More > Software update. Speakers with STR older than 1.0.13 need the desktop
  app once for it ("Update all speakers").
- The phone has to be in the same Wi-Fi as the speakers.
- The desktop app stays needed for the first install of STR on a speaker.

## iPhone and iPad

1. Install **TestFlight** from the App Store (Apple's app for beta versions). It
   needs iOS 16 or newer.
2. Open the TestFlight link from st-reborn.de/app (or scan its QR code in the
   desktop app) and tap "Accept" and "Install".
3. TestFlight tells you when a new beta build is there. A build runs for 90
   days; by then a newer one is out.

There is no Mac version of the app; on a Mac use the desktop app.

## Android

Google lets an app into Google Play only after a closed test, so the Android
beta has two steps:

1. **Join the tester group** (a Google Group, with the Google account you use
   on the phone). Only the group's managers see members' addresses.
2. **Accept the invitation in Google Play** with the second link, then install
   the app from there. Updates come through Google Play like for any other app.

**Please stay in the test for at least 14 days.** Google counts only testers
who stay opted in for 14 days in a row, and only once enough of them have, the
app may go into Google Play for everybody. Leaving and joining again starts
your 14 days over.

## What to look out for

- Does the app find all your speakers, also after the phone was away or asleep?
- Do the keys, groups, Spotify and the volume do what they do on the phone page?
- Anything that looks wrong or cut off at your text size or language.

## Reporting a bug

1. In the app, save a diagnostic file: on the phone page inside the app, under
   More, "Save diagnostic log". The app opens the share sheet; save it to your
   files or send it to yourself.
2. Open a report with the form **[Beta app from TestFlight or Google Play: bug](https://github.com/JRpersonal/streborn/issues/new?template=mobile-beta-bug.yml)**:
   phone model, system version, app version (shown in TestFlight or Google
   Play), speaker model, what you did and what happened, and the file.

Everything else (what works, ideas, questions) goes to the feedback thread
linked in the desktop app's App tab, or to
[GitHub Discussions](https://github.com/JRpersonal/streborn/discussions).
TestFlight's own "Send Beta Feedback" and Google Play's private feedback work
too, but only I see those, so other testers cannot add to them.

## Known limits of the beta

- Speakers with STR older than 1.17 show a note that they need an update.
- No first install of STR from the app: that stays in the desktop app.

## When does it go into the stores

Both apps go into the stores together, once Google has granted production
access after the closed test and no blocker bug is open (a crash on start,
speakers not found, the remote not loading). From then on the desktop app's
tab says "Get the app" and links to the stores.
