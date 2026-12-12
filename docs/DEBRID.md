# Debrid services and downloads

[Back to README](../README.md) · [Public instances](PUBLIC_INSTANCES.md)

A debrid service can prepare a torrent and provide a playable or downloadable file through your account. AIOSources supports **AllDebrid, Debrid-Link, Deepbrid, Premiumize, Real-Debrid and TorBox**.

## Add your account

1. Open **Debrid → Settings** and choose the service.
2. Add its API key through **Secrets**, select that secret and save.
3. Configure **Private source playback** directly below your debrid API keys when using private trackers. Optional controls, including **Cache availability** and **Operation capacity**, have their own collapsible sections.
4. Select the services you want when creating a Stremio or Torznab connection. You can use several services together.

Only configured services appear as download choices for the administrator. Public visitors use personal keys by default; the administrator can explicitly enable instance accounts under **Users → Public → Credentials**. Use accounts and access methods permitted by each service.

## Understand availability

| Status | Meaning |
| --- | --- |
| Cached | The service has a usable cached-availability observation for this release. |
| Not cached | The service confirmed that it was not cached when checked. |
| Unknown | It has not been checked, the service could not verify it, or the observation is no longer current. |

Services do not all expose the same availability information:

- **AllDebrid, Debrid-Link, Premiumize and TorBox** can provide reusable cached observations through their supported checks. Some checks can add an item to your account.
- **Deepbrid and Real-Debrid** rely on ready files already prepared in your account when a global cache check is unavailable. An absent account item remains **Unknown**.

Availability can change. A file removed from an account or no longer available may need preparation again. Errors and account limits are shown in the operation history; unknown results are not presented as verified cache misses.

## Download or prepare a release

In **Search**, open a title and choose a release. **Download** starts a ready file in your browser. For multi-file releases (software, games, music, books or direct torrent searches), use **Download all** to download every selectable file in a single `.zip` archive, or **Choose file** to pick one file. **Add to debrid** starts preparation; use **View operation** to follow it in **Debrid → History** and download when ready.

Browser downloads pass through your AIOSources instance without being saved to its disk (unless direct browser routing is configured in [Network](NETWORK.md)). Multi-file `.zip` downloads use TorBox's native ZIP link when available (in both relay and direct modes); for services without a native archive endpoint (including AllDebrid, Debrid-Link, Deepbrid, Premiumize and Real-Debrid), AIOSources unlocks each file lazily and streams an uncompressed `.zip` archive on the fly without writing to disk (up to 1,000 files, requires server-relayed download routing).

When antivirus scanning is enabled for your account and category, **Download & scan** sends the entire streamed ZIP to VirusTotal during the download. You get one report for the archive. The server reads each file once and stores no copy. If any file size is unknown or the ZIP exceeds the configured scan limit, you can still download the archive or select a single file to scan. If the reported sizes turn out to be wrong, the scan stops and the download continues.

[Stremio playback](NETWORK.md#stremio-playback) uses the same defaults as browser downloads. Admin and Trusted users inherit the debrid API route, while Public visitors open the link directly. You can override playback and downloads separately. Your service's bandwidth and account limits still apply.

An uncached private-source release requires an announce URL authorized for that account. Public visitors cannot use the administrator's announce URL. [Visitor announce URLs](PUBLIC_INSTANCES.md#private-sources) are optional and controlled by the administrator.

## Control checks and cleanup

In **Debrid → Settings**, **Automatically recheck availability** starts enabled for administrator accounts. While a requested title's cache window is valid, it retries incomplete checks with increasing delays. Disable it to stop automatic rechecks; explicit searches, playback and temporary-item cleanup still work. When any positive cached observation reaches half of its configured cache validity (50% lifetime remaining), AIOSources returns the cached result immediately and refreshes that entry asynchronously in the background using the caller's authorized credentials (kept only in ephemeral memory for visitor requests and never saved to disk or the database). Turning off instance accounts never falls back to an administrator key.

Connection **Filters** can restrict results to cached files or set result and cache-check limits. Leave **Maximum cached results** empty on a Stremio connection to inherit **Instance default** (configured in **Connections → Stremio → Settings → Stream defaults**, defaulting to `10`, with `0` for no limit) without writing a value into the manifest, or set a lower or higher value per connection. With a maximum cached-results target, existing local observations are reused; new checks stop once the target is reached, all candidates are verified, or the response timeout elapses (cumulative). Unchecked releases remain **Unknown**. These settings do not guarantee that a provider will return a particular number of files.

**Stream response timeout** controls how long to wait for availability results. Leave it empty to use **Instance default** (20 seconds), or set a different value for that connection. Cache checks share the 25-second Stremio request timeout and can finish earlier if enough results are available or the request is close to its deadline. On upgrade, the old five-second instance default becomes 20 seconds. Explicit connection overrides stay unchanged.

In Stremio connection **Filters**, enable **Use saved cache checks only** to list results without starting debrid availability requests. This works for private and public connections. Fresh saved checks are reused; missing or expired observations remain **Unknown**. Combine it with **Cached results only** to return only verified cached results. The cached limit then controls how many results are returned; otherwise it is inactive while saved-only checks are selected. Account validation when submitting a new public key, playback and independent automatic checks still use their normal service requests.

AIOSources cleans up only temporary items it can confirm it created and that are eligible under your cleanup settings. It does not remove unrelated personal library items. Use **Debrid → Statistics** and **History** to review availability, preparation and cleanup.

Public AllDebrid and Debrid-Link availability probes attempt to remove their confirmed temporary additions before finishing, including after cancellation. Verified, account-independent observations remain in the shared cache without keys or personal download links. An explicit playback or download preparation can retain the item it needs. Visitor cleanup cannot be resumed after a server crash because visitor credentials are not saved. Failed cleanup remains visible in History.

If a service blocks your server's address, configure an existing WARP or compatible outgoing proxy in [Network](NETWORK.md).
