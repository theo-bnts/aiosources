# Debrid & downloads

[Back to README](../README.md) · [App connectors](CONNECTORS.md) · [Network & proxies](NETWORK.md) · [Users & public access](USERS.md)

AIOSources integrates with **AllDebrid, Debrid-Link, Deepbrid, Premiumize, Real-Debrid, and TorBox** for cached availability checks, streaming playback, and browser downloads. Administrator keys live in **Administration → Security → Secrets**; public visitors supply personal keys encrypted in their browser unless instance accounts are explicitly authorized.

## Availability statuses

| Status | Meaning |
| --- | --- |
| **Cached** | A valid cached-availability observation exists for this release. |
| **Not cached** | The service explicitly confirmed the release was not cached when checked. |
| **Cache unverified** | Not checked yet, unable to verify, or the cached observation expired. |

Availability capabilities vary by provider: **AllDebrid, Debrid-Link, Premiumize, and TorBox** expose reusable cache checks (some checks temporarily probe an item in your account), while **Deepbrid and Real-Debrid** rely on ready items already present in your account when global cache checks are unavailable (leaving absent items **Cache unverified**).

## Browser downloads & streamed archives

From a title or direct torrent result in **Browse → Search**:

- **Download / Choose file:** Streams a ready file through AIOSources without saving it to disk (or opens directly when configured in [Network](NETWORK.md)).
- **Download all:** Delivers multi-file releases (such as software, games, music, or books) as a single `.zip` archive—using TorBox's native ZIP link when available, or lazily streaming an uncompressed `.zip` on the fly (up to 1,000 files, requires server-relayed download routing).
- **Add to debrid:** Queues uncached preparation and links to **Debrid → History** to track progress. An uncached private-source release requires an authorized announce URL.

## Antivirus scanning

Administrators can enable parallel **VirusTotal** scanning under **Administration → Security → Antivirus**, scoped by audience (admin, trusted, public), media category, max archive/file size, cache TTL, and per-minute/daily/monthly API quotas. When enabled, **Download & scan** streams the archive or selected file through VirusTotal during download without storing a local copy; if sizes exceed the configured limit or are unknown, normal download remains available.

## Cache checks, limits & cleanup

- **Proactive refresh:** Once a cached result has used **50% of its validity** (**Recheck cached results after**, `100` to wait until it expires), AIOSources serves the cached response immediately and refreshes it asynchronously in the background through the caller's network route, using the same account as the request: the visitor's own key, kept only in memory, or the instance account when you share it.
- **Uncached results:** A result that is not cached is checked again after **1% of the release age** (**Uncached result validity**), because an old release rarely becomes cached. Choose another share under **Debrid → Settings → Cache availability**. The rule is the same for your accounts and for visitors, and no result outlives **Cached and maximum uncached validity**. Once a service accepts a download from AIOSources, the release counts as new, so it is checked again soon whatever its age. An expired result is only checked again on the next request.
- **Extra checks:** A Stremio response stops checking once it knows enough cached results (**Cached results target**, instance default `10`, `0` to check as many as the time allows). Each service then checks up to `50` more releases in the background (**Extra checks after the response**, `0` to disable) with the same account, so later requests know more cached results. A new request always goes first. Only services with reusable cache checks are concerned, and a service that reported an error is left alone.
- **Connection limits & timeouts:** **Maximum results** limits the list of a Stremio or Torznab connection, with or without **Cached results only**. Torznab never contacts debrid services and only reads saved checks. Stremio connections also support **Use saved cache checks only** (skips live debrid checks) and **Stream response timeout** (instance default `20s`, bounded by the `25s` incoming Stremio request timeout).
- **Safe cleanup:** AIOSources automatically deletes only temporary items it can confirm it created during availability probes, leaving unrelated personal library items untouched. A cleanup interrupted by a brief outage is retried automatically; other failed cleanups remain visible in **Debrid → History**.
- **Refused server addresses:** Some services reject requests from data centers or VPNs even with a valid key. When AIOSources reports that a provider does not accept this server's address, confirm the sign-in email sent by the provider or route that service through another proxy in [Network](NETWORK.md).
