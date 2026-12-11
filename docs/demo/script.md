# Demo script: Community Tokens at the Vancouver AI Meetup

Wednesday 16 December 2026, in person, three minutes. Sev presents. His laptop is the producer and projects; his phone is the consumer. Production is https://communitytokens.org, release 81f05ce. Times and screen text come from `docs/demo/test-log.md` and the rehearsal recorded at the end of this file.

The stage enrollment is a re-enrollment: `sevslaptop` is enrolled at Sev's morning rehearsal (display name "Sev's laptop", location Vancouver), so the box keeps its owner key, its certificate and its ledger rows.

## Before the doors

### The evening before, from home

1. **Invites.** Make two, one for the stage and a spare:
   `deploy/admin.sh invite "Sev stage 16 Dec"` and `deploy/admin.sh invite "Sev spare 16 Dec"`.
   Each prints once (the gateway keeps only its hash), so copy each into the password manager as it prints. Confirm uses one invite per enrollment, a re-enrollment included.
2. **Agent release.** `curl -s https://communitytokens.org/dl/SHA256SUMS | grep darwin-arm64` shows a hash starting `2565b43b` for release 81f05ce; a later release shows its own. From 81f05ce on, the install command asks "Share which model? [1]" at the terminal. On this laptop the list reads `1. qwen4:35b-a3b`, so Sev types 1.
3. **The name on the Confirm page.** `scutil --get LocalHostName` prints `MacBook-Pro`, which the page shows as "Computer". To show another name, change it in System Settings > General > Sharing > Local hostname.
4. **Keep Qwen4 in memory.** Ollama unloads a model 5 minutes after its last call: in the rehearsal, `/api/ps` showed `expires_at` five minutes after each call, and the agent sets no other time. `launchctl setenv OLLAMA_KEEP_ALIVE 2h`, then quit and reopen Ollama (a restart of the laptop clears the setting). After the warm-up in step 11, `/api/ps` shows `expires_at` two hours ahead. Without the setting, make the warm-up call no more than 5 minutes before the phone beat.

### The morning of the demo, from home

5. **Raise the key limit.** `deploy/admin.sh key-rate 300` prints "300 keys an hour from one address". The venue's Wi-Fi puts the whole room behind one address, the default is 5 keys an hour, and Sev's own phone counts toward it. SSH to the gateway answers only from the home address, so every `admin.sh` step happens before leaving.
6. **Leave the live tests alone.** Run `test/e2e/e2e.sh` and the live walk at least an hour before doors, or skip them: each run takes keys from this address.

### At the venue, 15 minutes before the slot

7. **Power and sleep.** Laptop on its charger. In a spare terminal tab, `caffeinate -dimsu`. A sleeping laptop stays "Online" on its card for up to 45 seconds while calls to it go unanswered.
8. **Display.** 1920x1080 in System Settings > Displays, mirrored to the projector. The dashboard fits one screen full screen at 1920x1080 and scrolls below 1700x1040. Full screen is F11 on Windows and Linux; Chrome on macOS uses Control-Command-F, and unticking View > Always Show Toolbar in Full Screen hides the address bar.
9. **Fresh Chrome profile.** `open -na "Google Chrome" --args --user-data-dir="$(mktemp -d)" --no-first-run`. Each key link carries the key after `#k=`, and a used profile's history keeps it.
10. **Terminal.** A font the back row can read (24 pt), beside Chrome.
11. **Warm the box.** In the terminal, `~/.communitytokens/bin/ct-agent run`. On the phone: communitytokens.org, "Get an API key", tick "I accept this notice", "Get a key", "Open the messenger", and send "What is the capital of British Columbia?". This loads Qwen4 (first token 10.94 s from cold in the rehearsal) and calls the box name once (a name's first call waits about 5 s for its certificate). Warm it through the agent: the agent asks Ollama for a 32,768-token context, and a model loaded at another size, for example under `OLLAMA_CONTEXT_LENGTH`, reloads on the agent's first call (about 9 s). Then `curl -s http://127.0.0.1:11434/api/ps` lists `qwen4:35b-a3b` with `"context_length":32768`.
12. **Leave the phone's messenger open.** It holds the key until the tab closes or reloads.
13. **Stop the agent.** Ctrl-C in the terminal and wait for "stopped: sevslaptop is offline", so the demo starts with the card offline and one agent on the laptop.
14. **The page.** Chrome at https://communitytokens.org/#share-your-computer, the stage invite in the clipboard.

## The three minutes

Each beat lists what Sev does, what the screen shows and what he says. "Measured" is from the live tests and the rehearsal.

### 0:00 to 0:40 · Enroll the laptop

- **Do.** Under "Share your computer", paste the invite into "Invite code", type `sevslaptop` in "Box name", `Sev's laptop` in "Display name" and `Vancouver` in "Location (optional)". Press "Get the command", then "Copy". In the terminal, paste and press Enter. At "Share which model? [1]", type 1 and Enter.
- **Page.** "Run this command on the computer you want to share", the command, "The code in it works once, for 10 minutes." Below it: "This name is taken. To re-enroll that box, run the command on the computer that serves it, or enter its owner key." Then "Waiting for your computer", "Checking every 2 seconds."
- **Terminal.**
  ```
  Installed ct-agent in ~/.communitytokens/bin, checked against SHA256SUMS.

  This computer: MacBook-Pro
    Apple M4 Pro, 48 GB memory, 20 GPU cores, macOS 15.7.4, arm64
  Engine: Ollama 0.40.21 at http://127.0.0.1:11434
  Models:
    1. qwen4:35b-a3b: 56.8B, nvfp4, context 32768 (served)
    2. qwen3:8b: 8.2B, Q4_K_M, context 40960 (model maximum)
    3. qwen2.5:0.5b: 494.03M, Q4_K_M, context 32768 (model maximum)
  Share which model? [1] 1
  Sharing qwen4:35b-a3b.

  Confirmation code: XXX-XXX
  Type it on the page and press Confirm.
  ```
  With Qwen4 out of memory, its line reads "context 1048576 (model maximum)" instead.
- **Say.** "My laptop runs Qwen4 in Ollama. One command shares it: no administrator rights, and my laptop opens no port. It dials out to the network. The name is taken because I enrolled this laptop this morning."
- **Measured.** Rehearsal: command to question 2.04 s, to confirmation code 2.34 s, machine on the page 4.07 s after the command started. Live rerun: 2.27 s and 3.81 s.

### 0:40 to 1:00 · Confirm

- **Do.** Back to Chrome. Check "Computer" reads MacBook-Pro. Type the six characters into "Confirmation code" and press "Confirm".
- **Page.** "This computer ran the command": Computer MacBook-Pro, Chip Apple M4 Pro, Memory 48 GB, GPU cores 20, System macOS 15.7.4, arm64, Engine Ollama 0.40.21, Model shared "qwen4:35b-a3b (56.8B, nvfp4, context 32,768, served)". Above the field: "Type the confirmation code your terminal shows, then press Confirm. Confirm only if this is your computer." After Confirm: "Your box is live", the address `https://sevslaptop.communitytokens.org` and the API address, "This box keeps its owner key: the one you have still works." and "Your card is on the dashboard. It turns online when the agent connects."
- **Terminal.** "Enrolled sevslaptop.", "API: https://sevslaptop.communitytokens.org/v1", "Saved the box token in /Users/elevelate/.communitytokens/config.json", then "connected: sevslaptop is online at https://sevslaptop.communitytokens.org/v1, sharing qwen4:35b-a3b".
- **Say.** "The page shows the computer that ran the command. Anyone can read that code off the screen; only my Confirm puts the laptop online."
- **Measured.** Rehearsal: Confirm to "Your box is live" 0.10 s, terminal "connected" 1.04 s, card online 1.12 s. Live rerun: card online 0.93 s after Confirm.

### 1:00 to 1:15 · Card online

- **Do.** Click "the dashboard" in "Your card is on the dashboard.", then full screen (Control-Command-F in Chrome on macOS). The link opens `/dashboard#sevslaptop`, which scrolls to the card.
- **Dashboard.** The card "Sev's laptop" reads "Online", with "Location declared" Vancouver, the detected hardware and engine, and "qwen4:35b-a3b (56.8B, nvfp4, context 32,768, served)" under "Models detected". Above the cards, "Boxes online" reads 1, the Live Console adds "sevslaptop · Vancouver connected (Apple M4 Pro, 48 GB)" and Recent Activity adds "sevslaptop · Vancouver came online".
- **Say.** "This is my laptop's card: what it is, what it serves and whether it's online. Everything on it was detected by the agent or declared by me."
- **Measured.** Rehearsal: the dashboard loaded with its figures 1.54 s after the click; the phone's messenger read "Connected to Community Compute" again 1.02 s after the box went live.

### 1:15 to 1:45 · Call it from a phone

- **Do.** On the phone's messenger, open since the warm-up, choose "Creative Assistant", type the prompt and press "Send":
  "Write a two-line poem about neighbours sharing a laptop."
- **Phone.** "Connected to Community Compute", then "Creative Assistant (h:mm PM): ..." and a line such as "59 prompt and 17 completion tokens, first token in 0.44 s".
- **Projector.** The card's "Served ledger" reads "1 request" and the call's tokens. The terminal shows "request 1: qwen4:35b-a3b" and "request 1 done: 200, 59 prompt + 17 completion tokens, 0.7 s". Above the cards, the Live Console adds "call finished sevslaptop qwen4:35b-a3b 76 tokens" with the rate.
- **Say.** "My phone has a free key from the site. The call goes to the gateway in Canada, down my laptop's own connection, into Ollama and back."
- **Measured.** Rehearsal: first words on the phone 0.47 s after Send, whole answer 0.88 s.

### 1:45 to 2:05 · Ledger row

- **Do.** Scroll down past the cards to "Ledger".
- **Dashboard.** "Every call to a box, as counts. Refreshed every 5 seconds." Under "Last 50 calls", the newest row: the time, sevslaptop, qwen4:35b-a3b, the key's six characters, prompt tokens, completion tokens, first token, duration and 200.
- **Say.** "Every call is a row of counts: tokens in, tokens out, time to first token. The ledger keeps no prompt and no answer. The counts come from the engine's own report."
- **Measured.** Rehearsal: the row was in the ledger 0.08 s after the answer ended (59 prompt and 17 completion tokens, first token 360 ms, duration 800 ms, status 200). The dashboard's ledger shows it at its next refresh, within 5 s.

### 2:05 to 2:35 · Invite the room

- **Do.** Scroll back to the top of the dashboard.
- **Say.** "Open communitytokens.org on your phone. Tap Get an API key, tick the notice, then Get a key and Open the messenger. My laptop is the box you'll be talking to. It answers two of you at a time; the rest wait in the queue."
- **Dashboard.** "Keys issued today" and "Calls today" climb; the console adds a line per answered call.
- **Measured.** Rehearsal, one phone: key on screen 1.08 s and the messenger connected 6.1 s after opening the key section, without a person's taps; a factual question answered in 3.27 s and its follow-up in 2.75 s. Answers to factual and list questions can carry Markdown, which the messenger shows as typed, for example "\*\*Victoria\*\*".

### 2:35 to 2:45 · Close the agent

- **Do.** In the terminal, Ctrl-C.
- **Terminal.** "stopped: sevslaptop is offline".
- **Say.** "Closing the agent takes my laptop off the network."
- **Measured.** Rehearsal: "stopped" 0.08 s and card offline 0.16 s after Ctrl-C. Live tests: card offline 0.16 to 0.42 s.

### 2:45 to 3:00 · Card offline

- **Do.** Back to the dashboard.
- **Dashboard.** The card reads "Offline" with "Last seen" and the time; the console adds "sevslaptop · Vancouver offline"; Recent Activity adds "sevslaptop · Vancouver went offline". The room's messengers show "sevslaptop is offline".
- **Say.** "Offline within a second. The ledger keeps every call it served."
- **Measured.** Rehearsal: the phone's messenger read "test-rehearsal is offline" 2.1 s after Ctrl-C; the dashboard's cards refresh every 2 seconds.

After the talk, `~/.communitytokens/bin/ct-agent run` brings the box back for the room. Back home, `deploy/admin.sh key-rate 5` returns the limit to its default.

## Prompts

Each kind was probed warm on this laptop (Task 8b, native chat, thinking off, 0 leaks in 39 runs). Times are first answer word and whole answer, direct to Ollama.

| Contact | Kind | Prompt | First word | Whole answer |
|---|---|---|---|---|
| Creative Assistant | two-line creative | Write a two-line poem about neighbours sharing a laptop. | 0.21 to 0.35 s | 0.66 to 0.82 s |
| Research Assistant | short factual | What is the capital of British Columbia? | 0.22 to 0.41 s | 0.50 to 0.74 s |
| Coding Assistant | small code | Write a Python function that checks whether a word is a palindrome. | 0.21 to 0.28 s | 7.3 to 7.9 s |
| Engineering Assistant | one-paragraph explanation | In one paragraph, explain how a laptop at home can serve an AI model to people across the internet. | 0.24 to 0.32 s | 4.4 to 5.9 s |
| Research Assistant | follow-up turn | "What are three things to see in Vancouver?", then "Which of those is best on a rainy day?" | 0.33 to 0.58 s | 1.8 to 3.8 s |

Leave out prompts that ask for an exact number of words ("reply with exactly N words"): one in five of those runs leaked the model's reasoning into the answer. Leave out long pasted text: Ollama trims an over-long prompt without an error.

## Recovery

- **The page shows "Owner key" instead of "This box keeps its owner key".** `sevslaptop` was not enrolled before the talk, so this is its first enrollment. Press "Copy" and leave "Show" alone on the projector; paste the key into the password manager after the talk.
- **The terminal prints "enrollment code already used".** Someone redeemed the projected code first, and the page may show their computer. Leave Confirm alone. Scroll up, press "Get the command" again, "Copy", and run the new command. The invite still works: only Confirm uses it.
- **The page answers "invite already used".** Someone enrolled with the projected invite. Paste the spare invite into "Invite code" and press "Get the command".
- **A phone gets "key limit reached: 5 keys an hour from one address".** The morning's key-rate step did not happen, and `admin.sh` cannot reach the gateway from the venue. Ask the room to turn Wi-Fi off and get a key over mobile data, where each phone has its own address.
- **The card stays "Online" while the laptop sleeps.** It shows online for up to 45 seconds, and calls in that window go unanswered. Wake the laptop: the agent reconnects about 1.4 s after it wakes.
- **The phone's messenger asks for an API key.** The tab reloaded and the key went with it. On the phone: "Get an API key", tick the notice, "Get a key", "Open the messenger".
- **An answer loses track of the conversation.** Ollama trims a long conversation without an error, so the messenger's "Clear the conversation to start again." line may never appear. Press "Clear conversation".
- **The first answer takes about 11 seconds.** Qwen4 was unloaded. Say "the model is loading into my laptop's memory"; the next call answers in under a second.
- **The room's calls wait or get "box busy".** The box runs two calls at once; up to 20 more wait for up to 90 seconds.
- **The command stops with a curl error, or the terminal prints "Cannot reach https://communitytokens.org".** The venue network is blocking the laptop. Join the phone's hotspot, press "Get the command" again and run the new command.

## Rehearsal, 11 December 2026

Run once against production at 07:31 Vancouver time (14:31 UTC), release 81f05ce, on this laptop with Ollama 0.40.21 and qwen4:35b-a3b. The box was `test-rehearsal`: enrolled first as Sev's morning would be, warmed from the phone and stopped, then re-enrolled on the stage path with a second invite in the same temporary HOME. The page and the phone ran in headless Chrome (1920x1080 and 390x844), and the copied install command ran on a pseudo-terminal, where the agent asked "Share which model? [1]" and got qwen4's number. Test boxes are hidden from the dashboard's cards, console and ledger, so the card and ledger beats were timed from the box's own messenger, `/api/boxes/test-rehearsal` and `/api/ledger?include_test=1`.

The times below are the machine's share of each slot: they leave out a person's typing, window switching and talking, which fill the rest.

| Beat | Slot | Machine time | What it covers |
|---|---|---|---|
| 1 Enroll the laptop | 40 s | 4.75 s | page opened to the confirmation code and the machine on the page |
| 2 Confirm | 20 s | 1.25 s | Confirm to "Your box is live", the terminal's "connected" and the card online |
| 3 Card online | 15 s | 1.64 s | the dashboard loaded with its figures; the phone's messenger connected again |
| 4 Call it from a phone | 30 s | 1.00 s | Send to the whole answer (first words 0.47 s) |
| 5 Ledger row | 20 s | 0.08 s | answer ended to its row in the ledger (the dashboard refreshes every 5 s) |
| 6 Invite the room | 30 s | 6.05 s | a factual question and its follow-up from the phone |
| 7 Close the agent | 10 s | 0.16 s | Ctrl-C to the card offline |
| 8 Card offline | 15 s | 1.94 s | the phone's messenger showing the box offline |

Every beat finished inside its slot; the eight together took 17.0 s of machine time. The warm-up before them took 10.94 s to the first token, from cold. Afterwards the name was released (`/api/boxes/test-rehearsal` answers "unknown box"), and the owner key and the phone's key were disabled.
