# Running an Execution Node

An Execution Node is a computer that runs community tool plugins for communitytokens.org. The program is `ct-exec`. It dials out to the gateway, as `ct-agent` does, so the computer opens no port. When a vouched key calls a plugin tool, the gateway checks the call, signs a receipt for it and sends it down the node's connection. The node runs the plugin in a WebAssembly sandbox and sends back the text. Design: ADRs 0017 to 0019, 0023 and 0024 in `docs/adr/` and `docs/architecture/9-tools-domain-model.md`. The plugin side: [plugins.md](plugins.md).

## What a node operator takes on

- The [Community Rules](https://communitytokens.org/security#community-rules) cover people who run a node and people who call its tools. [ADR 0074](adr/0074-threat-model-for-community-tools-and-execution-nodes.md) lists the threats to an operator, the control for each and the risk that remains.
- The steward vouches for a node before it gets any call. Run a node when the steward knows who runs it.
- The node runs plugin code that a reviewed pull request added. Each plugin runs in a fresh sandbox with a memory limit, a deadline and no files, no environment and no sockets. Its one way out is a fetch to the hosts in its manifest.
- A plugin with outbound hosts makes those requests from this computer's network address. The steward binds each such plugin to the nodes that may run it.
- An operator can read the arguments and results of the calls their node runs. The node holds them in memory while a call runs and writes neither to disk. A caller who sends something private to a tool sends it to the node's operator as well.
- An operator controls the computer and the program that runs each call, so an operator can change a call's results and can keep its arguments and results. The plugin's pinned hashes are deployment integrity: they keep a cooperating node running the approved module under the approved manifest, and a node whose operator changes the program can bypass them. The steward's vouch for the node is the control on who runs it.
- The node stores a secret that a manifest names, such as an API key for a host, in `secrets.json` in the node directory. The value stays on this computer and goes out only in the header the manifest names, to the host the manifest pairs it with.
- The node's output lines carry the plugin name, a status and a duration. They hold no arguments and no results.

## Set up

The build covers macOS and Linux on arm64 and amd64, as `ct-agent`'s does. Run the node as a user of its own, so that the node directory and its files belong to one account.

### Steps for the steward

Run these on the gateway's server.

1. Make the node and note its token. It is shown once.

   ```
   ct-gateway admin add-node NAME
   ```

2. Vouch for the node. A node with no vouch gets no call.

   ```
   ct-gateway admin vouch node NAME
   ```

3. For each plugin with outbound hosts that this node may run:

   ```
   ct-gateway admin bind-plugin PLUGIN NAME
   ```

Hand the token to the operator through a private channel.

### Steps for the operator on Linux

1. Make the user and its directory, and the binary's folder owned by root, as root. The node account can write its own directory and cannot replace its program.

   ```
   useradd --system --create-home --home-dir /var/lib/ct-exec --shell /usr/sbin/nologin ct-exec
   install -d -m 0700 -o ct-exec -g ct-exec /var/lib/ct-exec
   install -d -m 0755 -o root -g root /opt/ct-exec
   ```

2. Download the binary for this computer and check it against `SHA256SUMS`. Use `arm64` or `amd64` for `ARCH`.

   ```
   cd /opt/ct-exec
   curl -fsSLO https://communitytokens.org/dl/ct-exec-linux-ARCH
   curl -fsSLO https://communitytokens.org/dl/SHA256SUMS
   sha256sum --check --ignore-missing SHA256SUMS
   install -m 0755 ct-exec-linux-ARCH ct-exec
   ```

3. Enrol. The token comes from standard input, so it stays out of the shell history and the process list.

   ```
   sudo -u ct-exec /opt/ct-exec/ct-exec enroll --server https://communitytokens.org --dir /var/lib/ct-exec
   ```

   Paste the token and press Enter. The command prints `enrolled with https://communitytokens.org`.

4. Put each plugin's `NAME.wasm` and `NAME.json` into `/var/lib/ct-exec/plugins/`, owned by `ct-exec`, then switch it on. The files come from the pull request that added the plugin. Copy `NAME.json` byte for byte: the gateway sends calls only to a node whose manifest has the approved SHA-256.

   ```
   sudo -u ct-exec /opt/ct-exec/ct-exec enable NAME --dir /var/lib/ct-exec
   ```

5. A plugin whose manifest names a secret needs its value. The value comes from standard input.

   ```
   sudo -u ct-exec /opt/ct-exec/ct-exec secret SECRET_NAME --dir /var/lib/ct-exec
   ```

6. Check the plugins. Each line shows whether the plugin is enabled, whether its module matches the manifest's hash and whether its secrets are present.

   ```
   sudo -u ct-exec /opt/ct-exec/ct-exec plugins --dir /var/lib/ct-exec
   ```

7. Download the unit `deploy/ct-exec.service` from the repository, install it and start the node, as root.

   ```
   curl -fsSLo /etc/systemd/system/ct-exec.service https://raw.githubusercontent.com/economyofwisdom/communitytokens.org/main/deploy/ct-exec.service
   chmod 0644 /etc/systemd/system/ct-exec.service
   systemctl daemon-reload
   systemctl enable --now ct-exec.service
   journalctl -u ct-exec.service -n 20 --no-pager
   ```

   The journal shows the node's output lines. The unit denies the node every address on private, loopback, link-local, carrier NAT, multicast, NAT64 and cloud metadata ranges, caps the process at 512 tasks, and allows 127.0.0.53 and 127.0.0.54, the systemd-resolved stub resolver that Ubuntu Server's `/etc/resolv.conf` names. A resolver on another private address needs an `IPAddressAllow=` line of its own. The unit leaves `MemoryDenyWriteExecute` off, since wazero's compiler maps executable memory. The unit ran on Ubuntu 26.04 (x86_64), where the node started, connected and answered a call; the resolver stub allowance is unmeasured. Check the journal for a `connected to` line after the first start. When the node stops on a fatal error it exits with status 78 and the unit stays stopped: re-run `enroll`, then `systemctl start ct-exec.service`.

### Steps for the operator on macOS

1. Make a standard user for the node in System Settings, Users and Groups, and sign in as that user.

2. Download the binary for this computer and check it. Use `arm64` on Apple silicon and `amd64` on Intel for `ARCH`.

   ```
   mkdir -p ~/.communitytokens/exec-bin && cd ~/.communitytokens/exec-bin
   curl -fsSLO https://communitytokens.org/dl/ct-exec-darwin-ARCH
   curl -fsSLO https://communitytokens.org/dl/SHA256SUMS
   shasum -a 256 --check --ignore-missing SHA256SUMS
   install -m 0755 ct-exec-darwin-ARCH ct-exec
   ```

3. Enrol, enable plugins and set secrets with the same `enroll`, `enable` and `secret` commands as on Linux. The directory defaults to `~/.communitytokens/exec`, so `--dir` is optional.

4. Run the node.

   ```
   ./ct-exec run
   ```

   Ctrl-C stops it.

## The commands

| Command | What it does |
|---|---|
| `ct-exec enroll --server URL` | Reads the node token from standard input and saves the configuration. It clears the pinned gateway key, so the next connection pins the key again. |
| `ct-exec enable NAME` | Switches a plugin on. |
| `ct-exec disable NAME` | Switches a plugin off. It applies on the next call. |
| `ct-exec secret NAME` | Reads a secret's value from standard input and saves it. It refuses a value that a plugin's load would refuse: one with a control character other than tab, a space or tab at either end, or no part of 16 bytes or more between spaces. |
| `ct-exec plugins` | Lists plugins: enabled, hash matches, secrets present. A secret counts as present when its value passes the same check, and a refused one is named with `refused`. |
| `ct-exec run` | Connects and serves calls until Ctrl-C. It exits with status 78 when it stops on a fatal error: the gateway's key changed, the gateway does not know the node token, or the configuration cannot be read. The unit then stays stopped until the operator re-runs `enroll` and starts it again. |
| `ct-exec version` | Prints the version and the revision. |

Each command except `version` takes `--dir PATH`. The node rereads its configuration, secrets and plugin files every five seconds, so `enable`, `disable` and `secret` apply without a restart. A plugin whose load runs past 30 seconds shows `skipped: load ran past its deadline`; the compile runs on, and the node loads the plugin again at each recheck until it loads. A plugin skipped for any other reason waits for a change to the configuration, the secrets or the plugin files. Before each call it also rereads `config.json`, so a `disable` applies on the next call. `enroll`, `enable`, `disable`, `secret` and the node's pinning of the gateway key take one lock, the file `.lock` in the node directory, so a command that runs while the node pins the key on its first connection waits for it and keeps its change.

## Receipts

The gateway signs a receipt for every call it sends. The node checks the signature against the gateway's key, which it pinned at its first connection, and appends the receipt and its signature as one line to `receipts.jsonl` in the node directory. A receipt holds the gateway's domain, the id of the gateway's key (`kid`), the call id, the node, the tool, the plugin's approved module SHA-256, the approved manifest's SHA-256, the time and the SHA-256 of the arguments. It holds no argument text.

Check a line against the gateway's published key:

1. Fetch the key.

   ```
   curl -fsS https://communitytokens.org/api/gateway-key
   ```

   The answer holds `alg` (`ed25519`), `key_id` and `public_key` (base64).

2. Each line of `receipts.jsonl` is a JSON object with `receipt` and `sig`, both base64 of bytes. The signature covers the exact bytes of `receipt`. Verify it with the public key from step 1 and any Ed25519 library, then read `receipt` as JSON. `kid` equals the answer's `key_id`.

3. To tie a receipt to its arguments, hash the arguments as the gateway sent them with SHA-256 and compare the hex with `args_sha256`.

The call id in a receipt is the id of the call's row in the gateway's `tool_calls` table, and that row holds the id of the key that made the call. To ask about a call, send the steward its call id. The steward reads the row from the gateway's database: no admin command looks up a call id today, and `ct-gateway admin tool-calls` prints counts by tool, node and status.

`receipts.jsonl` grows by one line per call and has no size bound. The node opens the file for each line, so a rotated file is replaced by a new one at the next call. On Linux, a logrotate file such as `/etc/logrotate.d/ct-exec` keeps a year of monthly files:

```
/var/lib/ct-exec/receipts.jsonl {
    su ct-exec ct-exec
    monthly
    rotate 12
    compress
    missingok
    notifempty
}
```

## When the gateway's receipt key changes

The receipt key signs receipts only. A node pins it at its first connection, and a node that meets another key stops: it runs no call and prints `stopped: the gateway's key changed from OLD to NEW; this node runs no call until its operator re-runs ct-exec enroll`. Under the unit it exits with status 78 and stays stopped. ADR 0023 records this design.

The steward rotates the key in three steps, on the gateway's server (`docs/operations.md`, "The receipt key"):

1. Tell each node's operator that the key will change.
2. Replace the key file with a new key, or remove it so the gateway makes one.
3. Restart the gateway.

Each operator then re-enrols their node:

1. Check the new key id. The answer's `key_id` matches the NEW id in the node's stop line.

   ```
   curl -fsS https://communitytokens.org/api/gateway-key
   ```

2. Enrol again. This clears the pinned key and keeps the enabled plugins and the secrets. Paste the node token and press Enter: the steward gave it to you, and `config.json` holds it as `token`.

   ```
   sudo -u ct-exec /opt/ct-exec/ct-exec enroll --server https://communitytokens.org --dir /var/lib/ct-exec
   ```

   On macOS, run `./ct-exec enroll --server https://communitytokens.org` in `~/.communitytokens/exec-bin`.

3. Start the node: `systemctl start ct-exec.service` as root on Linux, or `./ct-exec run` on macOS. The journal shows `pinned the gateway key NEW`, then `connected to`.

Receipts signed before the rotation verify under the old public key alone.


## Kill switches

Each one applies on the next call, with no restart, except removing a plugin's files, which applies within five seconds.

| Side | Switch | Effect |
|---|---|---|
| Steward | `admin pause-tools on` | Every plugin tool call is refused. |
| Steward | `admin disable-plugin NAME` | Calls to that plugin are refused. |
| Steward | `admin disable-node NAME` | The node gets no call, and its connection closes within 15 seconds. |
| Steward | `admin revoke-vouch node NAME` | The node gets no call. |
| Steward | `admin unbind-plugin PLUGIN NAME` | The node gets no call for a plugin with outbound hosts. |
| Operator | `ct-exec disable NAME` | The node stops running that plugin. |
| Operator | stopping the node (Ctrl-C, or `systemctl stop ct-exec`) | The connection closes and the gateway sends the node nothing. |
| Operator | removing a plugin's `.wasm` or `.json` file | The node stops announcing that plugin within five seconds. Calls in that window run the loaded module. |

The caller's answer to a refused call is a fixed text that names no reason.
