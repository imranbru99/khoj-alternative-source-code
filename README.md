<p align="center"><img src="web/static/icon.svg" width="72" alt="Postil logo"></p>
<h1 align="center">Postil: Khoj alternative in Go</h1>
<p align="center">A self-hosted second brain over a folder of plain notes, with links, search, questions and a sync command.<br>Full source code: public site, user panel, team roles, billing, support desk and admin.</p>

![A note with its links, mentions and related notes in the margin](docs/screenshots/note.jpg)

## What it does

Keep writing Markdown or Org files in the editor you like. Postil brings them to a server and writes in the margin: which notes link here, where a title is mentioned without a link, what is related and what you wrote on this day in other years.

- **Links both ways**: `[[note]]`, `[[note|other words]]` and Org links, with backlinks, tags, aliases and a map
- **Unlinked mentions**: places that name a note without linking to it, turned into links with one click
- **Daily notes**: add a line from the web, a phone shortcut or the terminal
- **On this day**: a week, a month and years before
- **Search**: words, phrases and your own list of words with the same meaning, and search by meaning when you connect an embeddings endpoint
- **Questions**: answers from your own notes, with a reference for each passage
- **Standing questions**: run every day, week or month and tell you only what is new since the last time
- **Two-way sync**: a small command for your computer that keeps both texts when two devices change one note
- **Versions, trash and restore** for every note
- **Private by default**: owners and support staff cannot open your notes in the app. Share one note with the workspace or by link
- **Import and export** as a .zip of plain files

## Screenshots

| Today | Ask your notes |
| --- | --- |
| ![Daily note, standing questions and earlier years](docs/screenshots/today.jpg) | ![Passages closest to a question](docs/screenshots/ask.jpg) |

| Two texts for one note | Map |
| --- | --- |
| ![Comparing a conflict copy with the note](docs/screenshots/conflict.jpg) | ![Map of linked notes](docs/screenshots/map.jpg) |

| Standing question | Devices |
| --- | --- |
| ![New passages since the last run](docs/screenshots/standing.jpg) | ![Device keys](docs/screenshots/sync.jpg) |

| Public site | Mobile |
| --- | --- |
| ![Home page](docs/screenshots/home.jpg) | <img src="docs/screenshots/mobile.jpg" width="260" alt="A note on a phone"> |

The notes in the demo workspace are samples, and the screenshots were taken without a language model.

## The sync command

Create a device key under **Sync**, then:

```bash
go build -o postil ./cmd/postil
./postil init -server http://127.0.0.1:8080 -dir ~/Notes
./postil status -dir ~/Notes
./postil sync -dir ~/Notes -watch 5s
```

`init` asks for the key. `status` shows what would happen and changes nothing.

- When a note changed on both sides, the server keeps its text and yours is saved next to it as a conflict copy. You compare them in the browser
- When one side deleted a note and the other side edited it, the edited note stays
- Notes deleted by a sync go to `.postil/trash` on the computer for 30 days, and to the trash on the server for 60 days
- If more than half of your notes would disappear, nothing is deleted until you confirm with `-allow-deletes`
- Only `.md`, `.markdown` and `.org` files are touched. Hidden files are left alone, symbolic links are never followed, and paths from the server cannot leave the folder
- A server that is not on your own computer needs HTTPS

`postil search`, `postil ask` and `postil add` work from the terminal as well.

## API example

A device key opens the notes of one person. It can read and write, only read, or only add lines, and it can be limited to a folder.

```bash
curl -X POST http://127.0.0.1:8080/api/v1/sync/capture \
  -H "Authorization: Bearer $DEVICE_KEY" \
  -d '{"text": "Buy rye flour #baking"}'

curl -X POST http://127.0.0.1:8080/api/v1/sync/ask \
  -H "Authorization: Bearer $DEVICE_KEY" \
  -d '{"question": "How long does the starter need in winter?"}'
```

The second call returns `answer`, `passages` and `model`. Every write names the revision it is based on, so an old copy cannot replace a newer text. The full list is on the `/docs` page.

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | Device keys for a person's own notes, workspace keys for shared templates and vocabulary |
| Data | Notes as a .zip of plain files, CSV export of templates and vocabulary |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Plan and payments, and everything below. No access to the private notes of others |
| Manager | Team, API keys, model and embeddings connection, activity log; can make a shared note private again |
| Editor | Own notes, public links, shared templates and vocabulary |
| Viewer | Own notes, questions and devices; can share with the workspace, but not publicly |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/khoj-alternative-source-code.git
cd khoj-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

Postil works without a model: it quotes the passages closest to a question. With a model, answers are written from these passages, and each reference leads back to a note. Any endpoint in the OpenAI chat format works, such as OpenAI, OpenRouter, Ollama or vLLM.

The **search by meaning** needs an embeddings endpoint in the OpenAI format. Set it with `EMBED_BASE_URL`, `EMBED_API_KEY` and `EMBED_MODEL`, or per workspace under **Settings, Search by meaning**. If it does not answer, the word search goes on. Passages of all notes in the workspace are sent to it, private ones included, so tell your team before you connect one.

Set it for the whole server with `LLM_BASE_URL`, `LLM_API_KEY` and `LLM_MODEL`, or per workspace under **Settings**. Keys are stored encrypted with AES-GCM.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         notes, search, questions, sharing, device API
internal/notes       Markdown and Org parsing, links, rendering, path rules
internal/syncer      sync engine
cmd/postil           sync command
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- Notes are Markdown and Org files of up to 500 KB. PDF, Word and picture files are not read or synced.
- Notes are stored as readable text in the database. Nobody can open the notes of another person in the app, but whoever runs the server can read the database file.
- The sync compares whole files. Two edits of one note are kept as two texts and are not merged line by line.
- Org support covers headings, lists, tables, links, tags, tasks and code. Agenda, clocking and Babel are not included.
- The word search knows English word endings. Other languages match whole words.
- There are no phone or desktop apps and no editor plugins. The web app works on a phone.
- The command was tested on Linux. It should build for macOS and Windows, but was not run there.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

## Notice

This is an independent project. It is not affiliated with, endorsed by or connected to Khoj, and contains none of its code. Khoj is a name of its owners and is used here only to describe the kind of product.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
