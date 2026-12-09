# Device Invites

A [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) plugin that gives each of your laptops its own key. You make an invite link in the management panel, open it on the laptop, and run one command there. The laptop gets a new command (`bolt` by default) that runs Claude Code through your proxy. You can see how much each device uses, and cut any one of them off with a click.

**Website:** [akhilasuraj.github.io/cliproxy-device-invites](https://akhilasuraj.github.io/cliproxy-device-invites/)

Devices also get a status line in Claude Code that shows the pool's usage (see [Status line on devices](#status-line-on-devices)). Automatic Cloudflare Tunnel setup is planned but is not in this version (see [What isn't in this version](#what-isnt-in-this-version)).

## Why

Sharing your proxy's one API key with every laptop means you can't tell them apart and can't cut one off without changing the key on all of them. Tools like Tailscale need software and a login on every device.

With Device Invites each device has its own key. The plugin checks it on every request. Revoking a device takes effect on its next request. Your proxy's own `api-keys` keep working as before, and plain `claude` on the laptop is left alone, so a laptop with its own Claude subscription keeps using that.

## What you need

- CLIProxyAPI v8.1.12 or newer, with plugins turned on.
- **A public HTTPS address for your proxy.** The laptops have to reach it from outside your network. This version does not set that up for you. Use whatever you already have, for example a [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/) on your own domain, and enter the address as `public_url`. Cloudflare's quick tunnels (`trycloudflare.com`) don't work, because they don't support streaming and Claude Code streams everything.
- On the laptop: Claude Code (setup warns if it's missing, and the command works once you install it), and bash with `curl` on Linux and macOS, or PowerShell on Windows. No admin rights or `sudo`.

## Install

Device Invites is not in the CLIProxyAPI plugin store yet. A store listing is planned. For now, install it by hand.

### By hand

1. **Turn on plugins.** In the management panel, open **Config Panel**, turn on **Enable Plugin System** and click **Save changes**. Or set `plugins.enabled: true` in `config.yaml`, as below.
2. Download `device-invites_<version>_<os>_<arch>.zip` for your platform from [Releases](https://github.com/akhilasuraj/cliproxy-device-invites/releases). You can check it against `checksums.txt`.
3. Unzip it. It contains one file: `device-invites.dll`, `.so` or `.dylib`.
4. Put it in your plugins folder (`plugins.dir`, `plugins` by default).
5. Turn on the plugin and set `public_url` in `config.yaml`, as below, and restart CLIProxyAPI.
6. **Open the page.** Choose **Device Invites** under **Plugins** in the panel's menu.

### Settings

```yaml
plugins:
  enabled: true
  configs:
    device-invites:
      enabled: true
      public_url: "https://claude.example.com"
      # data_dir: ""
```

| Setting | Meaning |
|---|---|
| `public_url` | The address the laptops use to reach your proxy, for example `https://claude.example.com`. A trailing `/` is removed. Without it, the Invite tab can't create links and public pages say "This proxy has no public address set." |
| `data_dir` | Folder for `devices.json`. Empty means a `device-invites` folder inside your user config folder. Changing it starts with an empty device list, so move `devices.json` to the new folder first. |

### Recommended: set `trusted-proxies`

Add this line to the top level of CLIProxyAPI's `config.yaml`:

```yaml
trusted-proxies: ["127.0.0.1", "::1"]
```

Your tunnel program (such as `cloudflared`) connects to the proxy from the same machine. Without this setting, CLIProxyAPI sees those requests as coming from localhost and treats them as local, and local requests can use the management API. With it, the proxy reads the real client address that the tunnel passes along, so requests that came through the tunnel count as remote and management stays blocked. The plugin can't read or change this setting, so check it yourself.

## Using it

### Invite a device

1. Open **Device Invites** in the panel, go to the **Invite** tab, enter a name for the device (shown in your list) and a command name, and click **Create link**. The command name defaults to `bolt`. It starts with a lowercase letter, then lowercase letters, digits or `-`, up to 32 characters in all.
2. The link is shown once. Copy it and send it to the laptop. It works once and expires after 30 minutes. Pending invites are listed with a countdown, and you can cancel one.
3. On the laptop, open the link. The page shows one command for Windows and one for Linux and macOS, and lets you download the script to read it first. Opening the page doesn't use up the invite, because chat apps open links to preview them. **Fetching the script does.**
4. Run the command. On Linux and macOS it looks like this:

   ```sh
   bash <(curl -fsSL "https://claude.example.com/v0/resource/plugins/device-invites/setup.sh?token=...&platform=$(uname -s)")
   ```

   On Windows, in PowerShell:

   ```powershell
   irm "https://claude.example.com/v0/resource/plugins/device-invites/setup.ps1?token=..." | iex
   ```

5. The script ends with a live test and prints `SUCCESS` or a plain error. Open a new terminal and type `bolt`.

The device shows **Waiting for first use** until its first request, then **Active**. If a script is fetched with a link that was already used, has expired or is unknown, the script only prints "This invite was already used or has expired. Ask for a new link."

### What the script does on the laptop

- Checks for `claude`. If it's missing, it warns and goes on.
- **Refuses to continue** if a command with that name already exists and wasn't made by this plugin. Ask for an invite with a different name. Running it again for the same name replaces only its own block.
- Saves the key in a file only you can read, and never in a shell startup file or a settings file:
  - Linux and macOS: `~/.config/<cmd>/key`
  - Windows: `%APPDATA%\<cmd>\key`
- Creates a separate Claude Code folder for the command: `~/.claude-<cmd>/` (Windows: `%USERPROFILE%\.claude-<cmd>\`). Your normal Claude Code settings and login are not touched.
- Adds the command:
  - **Linux and macOS:** a function between `# >>> <cmd> (device-invites) >>>` and `# <<< <cmd> (device-invites) <<<` marker lines in `~/.bashrc` and `~/.zshrc`, whichever exist. Your login shell's file is created if it's missing.
  - **Windows:** a `<cmd>.cmd` file in `%LOCALAPPDATA%\device-invites\bin`, whose folder is added to your **user** PATH, so the command works in PowerShell and Command Prompt. A matching function is also added to your PowerShell profile, but only when the execution policy a new window will get allows scripts. On the default policy (Restricted) the profile never runs, so only the `.cmd` file is used, and it works the same.
- The command runs `claude --settings <settings file> "$@"` with `ANTHROPIC_BASE_URL` (your public address), `ANTHROPIC_AUTH_TOKEN` (read from the key file each time it runs) and `CLAUDE_CONFIG_DIR` set for that one run. The settings file is `<cmd>-settings.json`: `{}`, or the status line setting when Node.js 22 or newer is installed (see below). Setup rewrites this file on every run, so hand edits to it are replaced when setup runs again.
- Writes nothing outside the user's own folders.

### Status line on devices

Claude Code on an invited laptop shows the proxy pool's usage in its status line:

- **Which pool account is in use**, as a letter, for example `Account: B`. This is the account that served the most recent successful Claude request through the proxy, from any client.
- **The 5-hour and weekly usage percentages**, with their reset times. They are that account's figures.
- **The pool size**, for example `Pool: 3 accounts`.

If the proxy can't be reached, it shows `Proxy: offline`. A reading taken from the status line's cache ends in `~`. A revoked device shows `Device: access revoked`.

It needs **Node.js 22 or newer** on the laptop. Setup turns the status line on only if `node --version` reports 22 or newer, and then the settings file runs `npx -y cpa-statusline@1.3.0 --device`. Otherwise setup prints a message and the status line stays off. Install Node.js, then make a new invite or click **Re-invite** for that device on the Devices tab (Re-invite keeps its name and history). Devices set up before 0.2.0 need **Re-invite** to get it too. Before the first figures arrive (just after a proxy restart), the line shows `Account: –` with no percentages.

The status line reads `/v0/resource/plugins/device-invites/usage` on your public address, with the device's own key. The reply holds the letter, the two percentages with reset times, and the number of accounts. No account emails or names ever reach the laptop.

### Devices

The **Devices** tab lists each device with its status (**Waiting for first use**, **Active** or **Revoked**), when it was last used, and the tokens it used in the last 7 days, with a bar relative to the busiest device. Where the proxy's usage record says which Claude account served the requests, it also shows "mostly on B". Accounts are shown as letters (A, B, C...), given in the order they're first seen. The **About** tab lists which account each letter means. That list is only on your panel page.

Daily totals (requests and input, output and cached tokens) are kept for 90 days.

### Revoke and invite again

Click **Revoke** on a device. Its next request gets `401 This device's access was revoked`. A key the plugin never issued gets `401 Unknown device key`. The revoked device stays in your list. To let that laptop back in, create a new invite. Or use the panel's **Re-invite** button: it gives the device a new key and keeps its name and usage history, and the old key stops working once the new link is used. The old key doesn't come back. Running the new invite on the same laptop with the same command name replaces the old block and key. A revoked device can be deleted for good with **Delete**, or all at once with **Delete all revoked**; its usage history goes too, and its name and command can be used again.

## Privacy

- **Devices can't see which account they use.** Anthropic's responses can carry an `anthropic-organization-id` header that is unique to the account. For requests made with a device key, the plugin removes it from the response, for normal and streamed replies. Account emails appear only on your panel page. This covers successful responses. Upstream error replies can bypass response interceptors when the proxy's `passthrough-headers` setting is on, so keep it off (the default).
- **Keys:** a device key is `dvk_` plus 32 random bytes. The plugin stores only a SHA-256 hash of keys and invite tokens, so `devices.json` can't be used to log in. The key itself lives only in the key file on the laptop.
- **Outside requests.** The plugin sends no telemetry, and its pages load nothing from other sites. The status line's figures come from Anthropic's rate-limit headers on requests that pass through the proxy anyway. When the account in use has no figures from the last 10 minutes, the plugin may call Anthropic's usage endpoint (`https://api.anthropic.com/api/oauth/usage`) with that account's own token, at most once every 5 minutes per account. It makes no other outside calls.
- **Disk:** one file, `devices.json`, written safely (temp file, then rename) and readable only by you. It holds devices, pending invites, usage totals and account letters. If it's corrupt, it is moved aside to `devices.json.corrupt-<unix time>` and the plugin starts empty.

## Security notes

- **The plugin's resource pages are public by design.** CLIProxyAPI serves everything under `/v0/resource/plugins/device-invites/` without a key. That is how a laptop with no login can open an invite link. The invite page and setup scripts only give anything out for a valid token. The panel page shell at `/v0/resource/plugins/device-invites/devices` holds no data. Its data comes from `/v0/management/device-invites/...`, which needs your management key.
- **Block the management API at your public address.** Add a rule at your edge (for example a Cloudflare WAF rule) that blocks paths containing `management` and `/plugin-pages` on the public host. The plugin's resource paths contain neither, so invites keep working. Together with `trusted-proxies` above, a device can't reach management.
- A device key works only as a client key. It gives no access to management or the panel.
- **Fails closed.** If the plugin is off or stops working, device keys stop working, and your own keys keep working. The plugin never blocks requests that don't use a device key.

## What isn't in this version

- **Automatic tunnel setup** (stage 2). You set up your own public HTTPS address and enter it as `public_url`.
- Per-device limits on models, quota or rate.
- Clients other than Claude Code. A device key would work as an API key elsewhere, but the scripts only set up Claude Code.

## Known limits

- **The name check is shallow.** On Linux and macOS the script checks that the name isn't already a command, and looks for an alias or function with that name in `~/.bashrc` and `~/.zshrc` only. A name defined somewhere else, such as `~/.bash_aliases`, may not be detected, and one of the two definitions would then override the other.
- **The Windows profile function is conditional.** It is only added when the execution policy allows scripts. The `.cmd` file works regardless.
- **A name conflict uses up the invite.** If the script stops because the name is taken, you need a new invite with a different name.
- **Revoked devices stay listed**, so you can see what happened.

## Uninstall a device

Do this on the laptop, with your command name in place of `bolt`.

- **Linux and macOS:** in `~/.bashrc` and `~/.zshrc`, delete the lines from `# >>> bolt (device-invites) >>>` to `# <<< bolt (device-invites) <<<`. Delete `~/.config/bolt/` (the key) and `~/.claude-bolt/`.
- **Windows:** delete `%APPDATA%\bolt\` (the key), `%USERPROFILE%\.claude-bolt\` and `%LOCALAPPDATA%\device-invites\bin\bolt.cmd`. Remove `%LOCALAPPDATA%\device-invites\bin` from your user PATH (Settings, then Environment Variables) if no other command uses it. If your PowerShell profile has a marked `bolt (device-invites)` block, delete it.

Then revoke the device in the panel, so the key is dead even if a copy remains.

## Uninstall the plugin

Remove the `device-invites` block from `plugins.configs` (or set `enabled: false`) and delete the library from your plugins folder. Device keys stop working at once. Optionally delete the data folder.

## Compatibility

- CLIProxyAPI v8.1.12 or newer. The plugin is built against the v8.1.12 SDK.
- Windows, Linux and macOS, on amd64 and arm64. Setup scripts are for Windows (PowerShell) and for Linux and macOS (bash).

## Build from source

You need Go (see `go.mod`) and a C compiler, because the plugin is a cgo shared library.

```sh
go test ./...
CGO_ENABLED=1 go build -buildmode=c-shared -trimpath -ldflags "-s -w" -o build/device-invites.so .
```

Use `.dll` on Windows and `.dylib` on macOS. Copy only the library into your plugins folder. You don't need the generated `.h` file.

## License

[MIT](LICENSE) © 2026 Akhila Abesinghe
