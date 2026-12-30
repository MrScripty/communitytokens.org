# Demo script: Community Tokens at the Vancouver AI Meetup

Wednesday 16 December 2026, in person, three minutes. Sev presents. His laptop is the producer and projects; his phone is the consumer. Production is https://communitytokens.org, release 81f05ce. Times and screen text come from `docs/demo/test-log.md` and the rehearsal recorded at the end of this file.

The stage enrollment is a re-enrollment: `sevslaptop` is enrolled from this laptop before the day (display name "Sev's laptop", location Vancouver; step 1 checks it), so the box keeps its owner key, its certificate and its ledger rows.

## Before the doors

### The evening before, from home

1. **sevslaptop, enrolled from this laptop.** `curl -s https://communitytokens.org/api/boxes/sevslaptop` returns the box's card, and `~/.communitytokens/bin/ct-agent status` prints "Box: sevslaptop". The stage depends on both: the "This name is taken" note, the kept owner key and the warm-up's `ct-agent run` in step 13. If the curl answers "unknown box" or the status prints "Not enrolled", make a third invite (`deploy/admin.sh invite "Sev home 15 Dec"`) and enroll from home with the flow of beats 1 and 2: box name `sevslaptop`, display name `Sev's laptop`, location `Vancouver`. If the page says the name is taken, enter the owner key from the password manager. A first enrollment shows the owner key once: press "Copy" and paste it into the password manager. Then Ctrl-C. At the venue an enrollment would spend the stage invite, and `admin.sh` cannot make another there.
2. **Invites.** Make two, one for the stage and a spare:
   `deploy/admin.sh invite "Sev stage 16 Dec"` and `deploy/admin.sh invite "Sev spare 16 Dec"`.
   Each prints once (the gateway keeps only its hash), so copy each into the password manager as it prints. Confirm uses one invite per enrollment, a re-enrollment included.
3. **Agent release and qwen4's number.** `curl -s https://communitytokens.org/dl/SHA256SUMS | grep darwin-arm64` shows a hash starting `2565b43b` for release 81f05ce; a later release shows its own. From 81f05ce on, the install command asks "Share which model? [1]" at the terminal, under a numbered list of Ollama's models. The agent numbers them in the order Ollama's `/api/tags` returns them and sorts nothing itself; Ollama returns them by last change, newest first, and `ollama list` prints the same order (on 11 December: qwen4:35b-a3b, qwen3:8b, qwen2.5:0.5b). qwen4:35b-a3b's place in `ollama list` is the number Sev types (1 on 11 December). A pull changes the order, so read the number again after one.
4. **The name on the Confirm page.** `scutil --get LocalHostName` prints `MacBook-Pro`, which the page shows as "Computer". To show another name, change it in System Settings > General > Sharing > Local hostname.
5. **Keep Qwen4 in memory.** Ollama unloads a model 5 minutes after its last call unless the call sets another time; in the rehearsal, `/api/ps` showed `expires_at` five minutes after each call. `ct-agent run` sets one on every call: `--keep-alive` takes a duration, 30m when left out, and the agent prints "qwen4:35b-a3b: Ollama keeps it loaded for 30 minutes after each call" as it starts. The warm-up in step 13 sets 2 hours, so Qwen4 stays loaded if the slot starts late; the stage's `ct-agent run` keeps the 30-minute default. Check the agent first: `~/.communitytokens/bin/ct-agent run --help` lists `-keep-alive`. If it does not (an agent from release 81f05ce or earlier), run `launchctl setenv OLLAMA_KEEP_ALIVE 2h`, then quit Ollama from its menu-bar icon and open it again. That setting reaches the Ollama app only, and a restart of the laptop clears it.

### The morning of the demo, from home

6. **Raise the key limit.** `deploy/admin.sh key-rate 300` prints "300 keys an hour from one address". The venue's Wi-Fi puts the whole room behind one address, the default is 5 keys an hour, and Sev's own phone counts toward it. SSH to the gateway answers only from the home address, so every `admin.sh` step happens before leaving.
7. **Set the answer cap for the demo hour.** `deploy/admin.sh max-tokens 1024` prints "1024 tokens per answer", or `deploy/admin.sh max-tokens 2048` prints "2048 tokens per answer" and lets a long answer run twice as far. The default is 4096; this step lowers it for the hour. On 11 December two answers stopped at 1,024 tokens after 20 to 25 s each, about 45 tokens a second, so a 2,048-token answer holds a slot for about 45 s. The gateway applies the cap within 2 seconds, and the messenger's line under a cut answer names it.
8. **Leave the live tests alone.** Run `test/e2e/e2e.sh` and the live walk at least an hour before doors, or skip them: each run takes keys from this address.

### At the venue, 15 minutes before the slot

9. **Power and sleep.** Laptop on its charger. In a spare terminal tab, `caffeinate -dimsu`. A sleeping laptop stays "Online" on its card for up to 45 seconds while calls to it go unanswered.
10. **Fresh Chrome profile.** `open -na "Google Chrome" --args --user-data-dir="$(mktemp -d)" --no-first-run`. Each key link carries the key after `#k=`, and a used profile's history keeps it. Maximize the window (Option-click its green button) and leave full screen off: full screen moves Chrome to a Space of its own, away from the terminal.
11. **Terminal.** A window at a font the back row can read (24 pt), covering about half the screen. Command-Tab brings it in front of Chrome and back; the beats name each switch.
12. **Mirroring off for now.** Step 16 puts the invite on the laptop's screen.
13. **Warm the box.** In the terminal, `~/.communitytokens/bin/ct-agent run --keep-alive 2h`; among its first lines, "qwen4:35b-a3b: Ollama keeps it loaded for 2 hours after each call". An agent without the flag (step 5's check) stops at once with "flag provided but not defined: -keep-alive"; then run `~/.communitytokens/bin/ct-agent run`, with step 5's `OLLAMA_KEEP_ALIVE` set and Ollama reopened. On the phone: communitytokens.org, "AI user", tick "I accept this notice", "Get a key", "Open the messenger", and send "What is the capital of British Columbia?". This loads Qwen4 (first token 10.94 s from cold in the rehearsal) and calls the box name once (a name's first call waits about 5 s for its certificate). Warm it through the agent: the agent asks Ollama for no context of its own, and on this laptop Ollama serves Qwen4 with 32,768 tokens (`/api/ps` on 2026-12-11, after one agent call from cold with `OLLAMA_CONTEXT_LENGTH` unset). Then `curl -s http://127.0.0.1:11434/api/ps` lists `qwen4:35b-a3b` with `"context_length":32768` and `expires_at` two hours after the call. A different `context_length` means `OLLAMA_CONTEXT_LENGTH` is set (`launchctl getenv OLLAMA_CONTEXT_LENGTH`): unset it with `launchctl unsetenv OLLAMA_CONTEXT_LENGTH`, then quit Ollama from its menu-bar icon and open it again.
14. **Leave the phone's messenger open.** It holds the key until the tab closes or reloads.
15. **Leave the agent running.** The warm-up's `ct-agent run` serves until the slot: the card stays online, the phone's messenger stays connected, and Ollama holds Qwen4 for the 2 hours the warm-up asked for. Beat 1 stops this run with Ctrl-C before the install command runs, so the command never meets an open run (a second run on the same box token stops at once with "already serving ...: stop it first", and with another model it can take the first run offline).
16. **The form.** Chrome at https://communitytokens.org/#share-your-computer. Paste the stage invite into "Invite code", type `sevslaptop` in "Box name", `Sev's laptop` in "Display name" and `Vancouver` in "Location (optional)". Scroll until "Get the command" sits at the top of the window, so the four fields are above the view. "Get the command" then scrolls the page down to the command, and the invite stays off the projector.
17. **Mirror.** Mirror the displays, optimized for the projector at 1920x1080, and check that the fields are still above the view. In the maximized window the dashboard has less than 1040 px of height, so its live windows keep their least height and the page scrolls; the beats say where to scroll.
18. **Window buttons.** On the projector use Maximize to enlarge a dashboard window (for example the network map or the console). Leave Minimize and Close alone on the dashboard during the demo, since they re-lay out its first screen; a reload restores every window.

## The three minutes

Each beat lists what Sev does, what the projected screen shows and what he says. "Measured" is from the live tests and the rehearsal.

### 0:00 to 0:40 · Enroll the laptop

- **Do.** Press "Get the command", then "Copy". Command-Tab to the terminal, where the warm-up's run is serving, press Ctrl-C and wait for "stopped: sevslaptop is offline". The box is offline from here until Confirm puts it back, and the phone's messenger shows "sevslaptop is offline" meanwhile. Then paste and press Enter. At "Share which model? [1]", type qwen4's number from step 3 and press Enter.
- **Page.** "Run this command on the computer you want to share", the command, "The code in it works once, for 10 minutes." Below it: "This name is taken. To re-enroll that box, run the command on the computer that serves it, or enter its owner key." Then "Waiting for your computer", "Checking every 2 seconds."
- **Terminal.** After Ctrl-C, "stopped: sevslaptop is offline" ends the warm-up's lines. The pasted command then prints:
  ```
  Downloading ct-agent-darwin-arm64 from https://communitytokens.org
  ######################################################################## 100.0%
  Installed ct-agent in ~/.communitytokens/bin, checked against SHA256SUMS.

  This computer: MacBook-Pro
    Apple M4 Pro, 48 GB memory, 20 GPU cores, macOS 15.7.4, arm64
  Engine: Ollama 0.40.21 at http://127.0.0.1:11434
  Models:
    1. qwen4:35b-a3b: 56.8B, nvfp4, context 32768 (served)
    2. qwen3:8b: 8.2B, Q4_K_M, context 40960 (model maximum)
    3. qwen2.5:0.5b: 494.03M, Q4_K_M, context 32768 (model maximum)
  Share which model? [1] 1
  Sharing qwen4:35b-a3b: context 32768 (served).

  Confirmation code: XXX-XXX
  Type it on the page and press Confirm.
  Waiting for Confirm on the page (up to 10 minutes).
  ```
  With Qwen4 out of memory, its line in the list, the Sharing line and the Confirm page read "context 1048576 (model maximum)" instead: each shows what Ollama reports. The agent asks Ollama for no context of its own, so a loaded Qwen4 shows the 32768 Ollama chose for this laptop, and the box's card says the same once it is online, while the load state holds.
- **Say.** "I stop the agent that has shared my laptop since I arrived, so my box is offline for these few seconds. My laptop runs Qwen4 in Ollama. One command shares it: no administrator rights, and my laptop opens no port. It dials out to the network. The name is taken because I enrolled this laptop earlier."
- **Measured.** Rehearsal: command to question 2.04 s, to confirmation code 2.34 s, machine on the page 4.07 s after the command started. Live rerun: 2.27 s and 3.81 s.

### 0:40 to 1:00 · Confirm

- **Do.** Read the code off the terminal, Command-Tab back to Chrome. Check "Computer" reads MacBook-Pro. Type the six characters into "Confirmation code" and press "Confirm".
- **Page.** "This computer ran the command": Computer MacBook-Pro, Chip Apple M4 Pro, Memory 48 GB, GPU cores 20, System macOS 15.7.4, arm64, Engine Ollama 0.40.21, Model shared "qwen4:35b-a3b (56.8B, nvfp4, context 32,768, served)". Above the field: "Type the confirmation code your terminal shows, then press Confirm. Confirm only if this is your computer." After Confirm: "Your box is live", the address `https://sevslaptop.communitytokens.org` and the API address, "This box keeps its owner key: the one you have still works." and "Your card is on the dashboard. It turns online when the agent connects."
- **Behind Chrome.** The terminal prints "Enrolled sevslaptop.", "API: https://sevslaptop.communitytokens.org/v1", "Saved the box token in ~/.communitytokens/config.json" (with the home folder written out), then "connected: sevslaptop is online at https://sevslaptop.communitytokens.org/v1, sharing qwen4:35b-a3b".
- **Say.** "The page shows the computer that ran the command. Anyone can read that code off the screen; only my Confirm puts the laptop online."
- **Measured.** Rehearsal: Confirm to "Your box is live" 0.10 s, terminal "connected" 1.04 s, card online 1.12 s. Live rerun: card online 0.93 s after Confirm.

### 1:00 to 1:15 · Card online

- **Do.** Click "the dashboard" in "Your card is on the dashboard." It opens `/dashboard#sevslaptop`, which scrolls to the card once the cards load. If the view stays at the top, scroll down to "Compute you can use". (The rehearsal's test box has no card on the dashboard, so this scroll is unrehearsed.)
- **Dashboard.** Under "Compute you can use", the card "Sev's laptop" reads "Online", with "Location declared" Vancouver, the detected hardware and engine, "qwen4:35b-a3b (56.8B, nvfp4, context 32,768, served)" under "Models detected", and its "Served ledger" count.
- **Say.** "This is my laptop's card: what it is, what it serves and whether it's online. Everything on it was detected by the agent, declared by me or counted by the ledger."
- **Measured.** Rehearsal: the dashboard loaded with its figures 1.54 s after the click; the phone's messenger read "Connected to Community Compute" again 1.02 s after the box went live.

### 1:15 to 1:45 · Call it from a phone

- **Do.** On the phone's messenger, open since the warm-up, choose "Creative Assistant", type the prompt and press "Send":
  "Write a two-line poem about neighbours sharing a laptop."
- **Phone.** "Connected to Community Compute", then "Creative Assistant (h:mm PM): ..." and a line such as "59 prompt and 17 completion tokens, first token in 0.44 s".
- **Dashboard.** The card's "Served ledger" goes up by one request and by the call's tokens. Behind Chrome, the terminal logs a "request" line and its "done: 200" line with the token counts.
- **Say.** "My phone has a free key from the site. The call goes to the gateway in Canada, down my laptop's own connection, into Ollama and back."
- **Measured.** Rehearsal: first words on the phone 0.47 s after Send, whole answer 0.88 s.

### 1:45 to 2:05 · Ledger row

- **Do.** Scroll down past the cards to "Ledger".
- **Dashboard.** "The ledger counts the calls a box answered. Refreshed every 5 seconds." Press the tab "Last 50 calls". Its first row is the newest: the time, sevslaptop, qwen4:35b-a3b, the key's six characters, prompt tokens, completion tokens, first token, duration and 200.
- **Say.** "Each call my laptop answers is a row of counts: tokens in, tokens out, time to first token. The ledger keeps no prompt and no answer. The counts come from the engine's own report."
- **Measured.** Rehearsal: the row was in the ledger 0.08 s after the answer ended (59 prompt and 17 completion tokens, first token 360 ms, duration 800 ms, status 200). The dashboard's ledger shows it at its next refresh, within 5 s.

### 2:05 to 2:35 · Invite the room

- **Do.** Press Fn-Left Arrow (Home on the MacBook keyboard) to go to the top of the dashboard.
- **Dashboard.** Community Stats; the Live Console with "sevslaptop · Vancouver connected (Apple M4 Pro, 48 GB)" and "call finished sevslaptop qwen4:35b-a3b" with the call's tokens and rate; Recent Activity is the tab beside it. As the room joins, "Keys issued" and "Calls" under "Today" climb and the console adds a line per answered call.
- **Phones.** Answers to factual and list questions often come in Markdown, and the messenger draws it: bold and italic words, bulleted and numbered lists, headings as bold lines, and code in a grey box that scrolls sideways. "\*\*Victoria\*\*" reads **Victoria**. A link shows its text and then its address in brackets, as plain text. Anything else in an answer, HTML included, shows as typed.
- **Say.** "Open communitytokens.org on your phone. Tap Get an API key, then in the window For your own code tick the notice, then Get a key and Open the messenger. My laptop is the box you'll be talking to. It answers two of you at a time, and up to 20 wait in line."
- **Measured.** Rehearsal, one phone: key on screen 1.08 s and the messenger connected 6.1 s after opening the key section, without a person's taps; a factual question answered in 3.27 s and its follow-up in 2.75 s.

### 2:35 to 2:45 · Close the agent

- **Do.** Command-Tab to the terminal and press Ctrl-C.
- **Terminal.** The room's "request" lines, then "stopped: sevslaptop is offline".
- **Say.** "Closing the agent takes my laptop off the network."
- **Measured.** Rehearsal: "stopped" 0.08 s and card offline 0.16 s after Ctrl-C. Live tests: card offline 0.16 to 0.42 s.

### 2:45 to 3:00 · Card offline

- **Do.** Command-Tab back to Chrome, then scroll down to "Compute you can use".
- **Dashboard.** At the top, "Boxes online" drops by one, the console adds "sevslaptop · Vancouver offline" and Recent Activity adds "sevslaptop · Vancouver went offline". Below, the card reads "Offline" with "Last seen" and the time. The room's messengers show "sevslaptop is offline".
- **Say.** "Offline within a second. The ledger keeps every call it served."
- **Measured.** Rehearsal: the phone's messenger read "test-rehearsal is offline" 2.1 s after Ctrl-C; the dashboard's cards refresh every 2 seconds.

After the talk, `~/.communitytokens/bin/ct-agent run` brings the box back for the room. Back home, `deploy/admin.sh key-rate 5` returns the limit to its default, and `deploy/admin.sh max-tokens 4096` sets the answer cap back to 4096, the default (a whole number from 1 to 32768 is accepted).

## Prompts

Each kind was probed warm on this laptop in Task 8b: native chat, thinking off, 0 leaks in 39 runs. The times are the probe's batch with the messenger's contact lines, three runs each: first answer word and whole answer, direct to Ollama.

| Contact | Kind | Prompt | First word | Whole answer |
|---|---|---|---|---|
| Creative Assistant | two-line creative | Write a two-line poem about neighbours sharing a laptop. | 0.21 to 0.35 s | 0.66 to 0.82 s |
| Research Assistant | short factual | What is the capital of British Columbia? | 0.22 to 0.41 s | 0.50 to 0.74 s |
| Coding Assistant | small code | Write a Python function that checks whether a word is a palindrome. | 0.21 to 0.28 s | 7.3 to 7.9 s |
| Engineering Assistant | one-paragraph explanation | In one paragraph, explain how a laptop at home can serve an AI model to people across the internet. | 0.19 to 0.32 s | 4.4 to 5.9 s |
| Research Assistant | follow-up turn | "What are three things to see in Vancouver?", then "Which of those is best on a rainy day?" | 0.27 to 0.58 s | 1.8 to 3.8 s |

Leave out prompts that ask for an exact number of words ("reply with exactly N words"): one in five of those runs leaked the model's reasoning into the answer. Leave out long pasted text: Ollama trims an over-long prompt without an error.

## Recovery

- **The page shows "Owner key" instead of "This box keeps its owner key".** `sevslaptop` was not enrolled before the talk, so this is its first enrollment. Press "Copy" and leave "Show" alone on the projector; paste the key into the password manager after the talk. If the button reads "Not copied", the browser refused the clipboard and the key stays masked: keep the tab open, and after the talk, with mirroring off, press "Show" and copy it by hand.
- **The terminal prints "enrollment code already used".** Someone redeemed the projected code first, and the page may show their computer. Leave Confirm alone. Scroll up, press "Get the command" again, "Copy", and run the new command. The invite still works: only Confirm uses it. Its field shows dots on the projector; leave its "Show" alone.
- **The page answers "invite already used".** Someone enrolled with the invite. Paste the spare invite into "Invite code" and press "Get the command".
- **The terminal prints "is already serving sevslaptop from ... so this run ends here" after Enrolled.** Step 15's agent was still running in another tab. Leave it: it takes the new enrollment within about 5 seconds and keeps serving, and its tab prints "has a new box token; connecting with it" and then "connected".
- **A phone gets "key limit reached: 5 keys an hour from one address".** The morning's key-rate step did not happen, and `admin.sh` cannot reach the gateway from the venue. Ask the room to turn Wi-Fi off and get a key over mobile data, where each phone has its own address.
- **The card stays "Online" while the laptop sleeps.** It shows online for up to 45 seconds, and calls in that window go unanswered. Wake the laptop: the agent reconnects about 1.4 s after it wakes.
- **The phone's messenger asks for an API key.** The tab reloaded and the key went with it. On the phone: "Get an API key", then in the window For your own code tick the notice, "Get a key", "Open the messenger".
- **An answer loses track of the conversation.** Ollama trims a long conversation without an error, so the messenger's "Clear the conversation to start again." line may never appear. Press "Clear conversation". Once a conversation's prompt and answer tokens reach 80% of the model's 32,768-token context, the messenger warns under the answer: "This conversation is near the model's 32,768-token context."
- **An answer ends with "This answer stopped at the 1,024-token limit."** The answer reached the cap, and the line names the cap in force. Press "Continue" under it: the messenger sends "Continue from where you stopped." as the next message, with the cut answer in the conversation. A higher cap is set from home before the doors (step 7); `admin.sh` cannot reach the gateway from the venue.
- **The first answer takes about 11 seconds.** Qwen4 was unloaded. Say "the model is loading into my laptop's memory"; the next call answers in under a second.
- **The room's calls wait or get "box busy".** The box runs two calls at once; up to 20 more wait for up to 90 seconds.
- **The command stops with a curl error, or the terminal prints "Cannot reach https://communitytokens.org".** The venue network is blocking the laptop. Join the phone's hotspot, press "Get the command" again and run the new command.
- **A window was closed or minimized on the projector.** Its button is in the taskbar at the bottom; a reload restores every window.

## Rehearsal, 11 December 2026

Run once against production at 07:31 Vancouver time (14:31 UTC), release 81f05ce, on this laptop with Ollama 0.40.21 and qwen4:35b-a3b. The box was `test-rehearsal`: enrolled first, as `sevslaptop` is before the day, warmed from the phone and stopped, then re-enrolled on the stage path with a second invite in the same temporary HOME. The page and the phone ran in headless Chrome (1920x1080 and 390x844), and the copied install command ran on a pseudo-terminal, where the agent asked "Share which model? [1]" and got qwen4's number. Test boxes are hidden from the dashboard's cards, console and ledger, so the card and ledger beats were timed from the box's own messenger, `/api/boxes/test-rehearsal` and `/api/ledger?include_test=1`. The window switches and scrolls in the beats above came after the rehearsal and are unrehearsed.

The times below are the machine's share of each slot: they leave out a person's typing, window switching and talking, which fill the rest.

| Beat | Slot | Machine time | What it covers |
|---|---|---|---|
| 1 Enroll the laptop | 40 s | 4.75 s | page opened to the confirmation code and the machine on the page |
| 2 Confirm | 20 s | 1.12 s | Confirm to the card online, after "Your box is live" (0.10 s) and the terminal's "connected" (1.04 s) |
| 3 Card online | 15 s | 1.54 s | the click to the dashboard loaded with its figures; the phone's messenger connected again 1.02 s after the box went live |
| 4 Call it from a phone | 30 s | 0.88 s | Send to the whole answer (first words 0.47 s) |
| 5 Ledger row | 20 s | 0.08 s | answer ended to its row in the ledger (the dashboard refreshes every 5 s) |
| 6 Invite the room | 30 s | 6.05 s | a factual question and its follow-up from the phone |
| 7 Close the agent | 10 s | 0.16 s | Ctrl-C to the card offline |
| 8 Card offline | 15 s | 2.1 s | Ctrl-C to the phone's messenger showing the box offline |

The warm-up before the eight beats took 10.94 s to the first token, from cold. Afterwards the name was released (`/api/boxes/test-rehearsal` answers "unknown box"), and the owner key and the phone's key were disabled.
