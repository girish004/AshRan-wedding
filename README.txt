ASHWATHA & RANJITH WEDDING INVITATION
=====================================

Run it locally:
  cd server
  ADMIN_PASSWORD=choose-a-password go run .
  Open http://localhost:8080

The Go server (server/) serves the invitation page and stores:
- RSVPs: name, mobile, attending yes/no, number of guests, optional wish.
  Submitting again with the same mobile number updates that RSVP.
- Quiz answers: guests type their name before question 1; their picks are
  saved when they finish all the questions.
Everything goes into a SQLite file at server/data/invitation.db.

See the replies:
  http://localhost:8080/admin  (username: admin, password: your ADMIN_PASSWORD)
  The admin page shows totals, all RSVPs and wishes, quiz counts, and who
  picked what. Downloads: /admin/rsvps.csv and /admin/quiz.csv (one row per
  guest, one column per question).

Server options: -addr :8080   -site ..   -db data/invitation.db
Tests: cd server && go test ./...

Opening index.html directly (double-click) still shows the page, but RSVPs and
quiz answers can't be sent without the server.

Before publishing:
1. Write quiz questions 2-5: edit the QUIZ list near the bottom of index.html.
2. Background music is assets/katrinsong.mp3 (make sure you have the rights to
   use it). The page opens on a wine curtain; tapping it parts the curtain,
   starts the music and reveals the invitation.
   The music button mutes and unmutes it.
3. Add more gallery photographs if desired.
4. Optional tall (9:19) hero photo for phones: save it as
   assets/couple-cover-tall.jpeg and add this line after the .hero rules in index.html:
   @media (max-aspect-ratio:3/4){.hero{--hero-photo:url("assets/couple-cover-tall.jpeg")}}

Hosting (not set up yet):
Netlify Drop only hosts static files, so it can't run the Go server. It needs a
VPS or a container host (Fly.io, Render, Railway...) with a persistent disk for
the database file, served over HTTPS. Before going public, add rate limiting
on /api/ and use a strong ADMIN_PASSWORD: the database holds guests' mobile
numbers.

Event details currently included:
Wedding: 20 January 2027, 6:30 AM, Kundrathur Murugan Temple, Chennai.
Reception: 20 January 2027, 7 PM onwards, SPP Gardens, Hanu Reddy Pavilion,
Maduravoyal, Chennai.
