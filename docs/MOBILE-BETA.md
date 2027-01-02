# The ST Reborn app for iPhone and Android

STR's own app for iPhone and Android finds your speakers on its own and opens
their remote, with presets, groups and Spotify, like the phone page in your
browser, but as a real app. On the iPhone it is in the
[App Store](https://apps.apple.com/app/id6851684276). On Android it runs as a
public beta before it goes into Google Play. This page says how to get it, what
to look out for in the beta and how to report a bug.

The current links are on **[st-reborn.de/app](https://st-reborn.de/app)**.
The ST Reborn desktop app shows them in its own tab, "📱 Get the app"
("📱 App (Beta)" in STR 1.26.3 and older), with a QR code for each, and the
phone page of every speaker shows them under More. STR 1.26.3 and older still
show TestFlight for the iPhone; the App Store is the normal way there too.

## Before you start

- Your speakers need **STR 1.17 or newer**. Start the update in the app under
  More > Software update. Speakers with STR older than 1.0.13 need the desktop
  app once for it ("Update all speakers").
- The phone has to be in the same Wi-Fi as the speakers.
- The desktop app stays needed for the first install of STR on a speaker.

## iPhone and iPad

Install **[ST Reborn from the App Store](https://apps.apple.com/app/id6851684276)**.
It needs iOS 15 or newer, and updates come like for any other app.

There is no Mac version of the app; on a Mac use the desktop app.

### Early builds through TestFlight

Only if you want to test new builds before they reach the App Store:

1. Install **TestFlight** from the App Store (Apple's app for beta versions). It
   needs iOS 16 or newer.
2. Open the [TestFlight link](https://testflight.apple.com/join/gwrdcruM)
   and tap "Accept" and "Install".
3. TestFlight tells you when a new beta build is there. A build runs for 90
   days; by then a newer one is out.

If you joined the beta before, the app keeps working and TestFlight keeps
updating it. To go over to the App Store version, install it from the App Store;
it replaces the TestFlight one.

## Android (beta)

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
2. Open a report with the form **[ST Reborn app from the App Store, TestFlight or Google Play: bug](https://github.com/JRpersonal/streborn/issues/new?template=mobile-beta-bug.yml)**:
   phone model, system version, app version (shown in the App Store,
   TestFlight or Google Play), speaker model, what you did and what happened, and the file.

Everything else (what works, ideas, questions) goes to the feedback thread
linked in the desktop app's tab for the app, or to
[GitHub Discussions](https://github.com/JRpersonal/streborn/discussions).
TestFlight's own "Send Beta Feedback" and Google Play's private feedback work
too, but only I see those, so other testers cannot add to them.

## Known limits

- Speakers with STR older than 1.17 show a note that they need an update.
- No first install of STR from the app: that stays in the desktop app.

## When does the Android app go into Google Play

The iPhone app is in the App Store. The Android app follows into Google Play
once Google has granted production access after the closed test and no blocker
bug is open (a crash on start, speakers not found, the remote not loading). The
desktop app and the phone page then link to Google Play instead of the test.
