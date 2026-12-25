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
Everything goes into Postgres when DATABASE_URL is set, otherwise into a
SQLite file at server/data/invitation.db.

See the replies:
  http://localhost:8080/admin  (username: admin, password: your ADMIN_PASSWORD)
  The admin page shows totals, all RSVPs and wishes, quiz counts, and who
  picked what. Downloads: /admin/rsvps.csv and /admin/quiz.csv (one row per
  guest, one column per question).

The page lives in server/site/ (index.html and assets/) and is built into the
binary, so edit it there and rebuild or push; the binary needs no other files.

Server options: -addr :8080   -db data/invitation.db (SQLite only)
  -site DIR serves index.html and assets/ from DIR instead of the built-in copy
Tests: cd server && go test ./...
  Against Postgres too: TEST_DATABASE_URL=<url of an empty test database> go test ./...
  (the tests empty its rsvps and quiz_answers tables)

Opening server/site/index.html directly (double-click) still shows the page, but RSVPs and
quiz answers can't be sent without the server.

Before publishing:
1. Write quiz questions 2-5: edit the QUIZ list near the bottom of server/site/index.html.
2. Background music is server/site/assets/katrinsong.mp3 (make sure you have the rights to
   use it). The page opens on a wine curtain; tapping it parts the curtain,
   starts the music and reveals the invitation.
   The music button mutes and unmutes it.
3. Add more gallery photographs if desired.
4. Optional tall (9:19) hero photo for phones: save it as
   server/site/assets/couple-cover-tall.jpeg and add this line after the .hero rules in index.html:
   @media (max-aspect-ratio:3/4){.hero{--hero-photo:url("assets/couple-cover-tall.jpeg")}}

Hosting on Google Cloud Run:
Cloud Run's disk is wiped whenever an instance stops, so set DATABASE_URL to a
Postgres database; the tables are created on first start. Service settings:
- Container command and arguments: leave empty.
- Variables: ADMIN_PASSWORD (long and random) and DATABASE_URL.
- Cloud SQL for Postgres: add the instance under "Cloud SQL connections" and use
  DATABASE_URL=host=/cloudsql/PROJECT:REGION:INSTANCE user=USER password=PASS dbname=DB
- Neon or Supabase (free tiers): paste their connection string, which ends in
  ?sslmode=require.
- Each instance keeps up to 4 database connections; keep maximum instances low
  enough for the database's connection limit.
Netlify Drop only hosts static files, so it can't run the Go server. Before
going public, add rate limiting on /api/: the database holds guests' mobile
numbers.

Event details currently included:
Wedding: 20 January 2027, 6:30 AM, Kundrathur Murugan Temple, Chennai.
Reception: 20 January 2027, 7 PM onwards, SPP Gardens, Hanu Reddy Pavilion,
Maduravoyal, Chennai.
