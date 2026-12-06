# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

A developer who runs CLIProxyAPI on their own machine with several Claude subscriptions behind it, and who also works on other laptops that are not logged into those accounts. They want those laptops to use the proxy without sharing the one main API key, and to cut any single device off. They open the plugin's page now and then to invite a laptop, check which devices are active, or revoke one.

## Product Purpose

Device Invites is a CLIProxyAPI plugin. The owner creates a single-use invite link in the management panel and opens it on a laptop. A one-line command there installs a separate command (`bolt` by default) that runs Claude Code through the proxy with that device's own key. The plugin checks the key on every request, counts each device's usage, and revokes a device on its next request. Success means a laptop is set up in a minute, the owner can tell devices apart, and no device ever learns which Claude account it used or gets any management access.

## Positioning

Per-device keys with no software or login on the laptop beyond one setup command, unlike VPN-style tools. A plugin inside the owner's own proxy, not a hosted service. Installed by hand from GitHub Releases for now; a CLIProxyAPI plugin store listing is planned. The owner provides their own public HTTPS address; automatic Cloudflare Tunnel setup comes later. Invited laptops get a Claude Code status line that shows the pool's usage.

## Operating Context

- Installed by hand from GitHub Releases (a plugin store listing is planned); settings (`public_url`, `data_dir`) live in `config.yaml` under `plugins.configs.device-invites`, and can be edited on the panel's Plugins page.
- The panel page is served by the plugin and shown in an iframe inside the management panel. Its data loads only with the management key.
- The invite page and setup scripts are public resource routes under `/v0/resource/plugins/device-invites/`, opened from a laptop's browser or shell, usually after the owner sends the link in a chat.
- Used occasionally: when adding a laptop, or when checking or revoking one.

## Capabilities and Constraints

- Plugin id `device-invites`, title "Device Invites". Registers a frontend auth provider (never exclusive, so native keys keep working), management routes, a usage plugin and response interceptors.
- Device key: `dvk_` plus 32 random bytes. Only SHA-256 hashes of keys and invite tokens are stored. Unknown key: 401 "Unknown device key". Revoked key: 401 "This device's access was revoked".
- Invites last 30 minutes and work once; fetching the script uses the invite, opening the page doesn't.
- Resource routes are public and GET-only: `/invite`, `/setup.sh`, `/setup.ps1`, `/usage` (needs a device key) and the panel shell `/devices`. Management routes (`page`, `invites`, `invites/cancel`, `devices/revoke`) live under `/v0/management/device-invites/`. No route path outside `/v0/management/` contains the word "management", so an edge rule that blocks that word still lets invites work.
- Removes the `anthropic-organization-id` response header for device requests.
- Files on disk: `devices.json` (mode 0600) in the user config folder or `data_dir`. On a laptop: a key file, a `.claude-<cmd>` folder, a marked block in shell startup files or the PowerShell profile, and on Windows a `.cmd` file whose folder is on the user PATH.
- Device status line: needs Node.js 22 or newer on the laptop, otherwise setup leaves it off (install Node, then make a new invite or use Re-invite for that device, which keeps its name and history). Setup writes `<cmd>-settings.json` with `npx -y cpa-statusline@1.3.0 --device` and rewrites that file on every run, so hand edits are replaced. It reads the public GET route `/usage` with the device's own key and shows the account letter ("Account: B"), 5-hour and weekly percentages with reset times, and the pool size. No emails or names reach the laptop. Failures show "Proxy: offline", a cached reading ends in "~", and a revoked device shows "Device: access revoked". Devices set up before 0.2.0 need Re-invite.
- The figures come from Anthropic's rate-limit headers on requests the proxy already handles. When the account in use has none from the last 10 minutes, the plugin may call `https://api.anthropic.com/api/oauth/usage` with that account's own token, at most once every 5 minutes per account. That is its only outside call.
- No automatic tunnel and no per-device limits.
- Terms used in the UI: Waiting for first use, Active, Revoked, Expired, Used; "invite", "device", "public address", "account letters".

## Brand Commitments

- Name: Device Invites. MIT licensed, open source on GitHub (akhilasuraj/cliproxy-device-invites).
- The panel page must fit the CLIProxyAPI management panel (same tokens as use-it-or-lose-it), work at phone width, and make no outside requests from the page itself.
- Plain, honest copy: short sentences that say what the plugin does and its limits.

## Evidence on Hand

- README, and the About tab's "How it works" topics.
- No screenshots, testimonials, user counts or benchmarks exist. Do not invent them. Any screenshot must use demo data and `@example.com` addresses.

## Product Principles

1. Each device gets its own key, and the owner can cut it off.
2. Never get in the proxy's way: a fault in the plugin must not block requests that don't use a device key.
3. Hide the account: devices never see emails, IDs or plans.
4. Never change the laptop's plain `claude`, or a command that already exists.
5. Show the truth, including limits.
6. Never show real account emails publicly; screenshots and examples use demo data and `claude.example.com`.
