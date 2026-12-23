# Network & proxies

[Back to README](../README.md) · [Deployment & maintenance](DEPLOYMENT.md) · [Security policy](../.github/SECURITY.md)

**Administration → Network** separates **Incoming** proxy trust (identifying visitor IPs behind reverse proxies) from **Outgoing** routing (directing upstream source, metadata, debrid, download, or playback traffic through configured proxies).

## Incoming proxies

Configure **Network → Incoming** whenever AIOSources sits behind Cloudflare, a tunnel, or another reverse proxy:

1. Select the **IP address header** (`CF-Connecting-IP` or `X-Real-IP` for a single IP; `X-Forwarded-For` for a comma-separated IP chain).
2. List **Trusted proxy addresses** (IPs or CIDRs—such as your tunnel connector network or [Cloudflare's IP ranges](https://www.cloudflare.com/ips/)).
3. Enable **Trust an incoming proxy header** and verify the detected visitor address.

Never trust arbitrary address headers from untrusted networks, and prevent direct connections that bypass your gateway. Missing or untrusted headers fall back to the direct connection IP. Correct incoming-proxy configuration prevents public rate limits (**Administration → Security → Limits**) from blocking all visitors under a single proxy address.

## DNS

The provided Compose files resolve domain names through Cloudflare (`1.1.1.1`), source addresses included. This is only a default: remove the `dns` entry to use the host's resolver, which names on your local network (such as `jackett.lan`, Pi-hole, or AdGuard records) require. Docker service names work either way.

## Outgoing proxies

Under **Network → Outgoing**, define HTTP(S) (`http://`, `https://`) or SOCKS5 (`socks5://`, `socks5h://`) proxies—such as Cloudflare WARP in proxy mode or a VPN proxy container—along with optional authentication in **Secrets**. HTTP proxies must support HTTPS tunneling.

- **Docker networking:** The proxy address must be reachable from inside the AIOSources container (`127.0.0.1` refers to the container itself, not the host; use a service name on the shared Docker network).
- **Granular routing & fail-closed behavior:** Assign a default route or override individual sources, metadata providers, debrid services, remote catalogs, alert channels, browser downloads, and Stremio playback. If an assigned proxy becomes unreachable, requests fail safely rather than silently falling back to a direct connection.

### MediaFlow Proxy Light

For debrid API routing via **MediaFlow Proxy Light**, configure it on a trusted network with:

```yaml
APP__PROXY__FOLLOW_REDIRECTS: "false"
RUST_LOG: "info,actix_web::middleware::logger=off"
```

Disabling access request logging prevents decrypted provider keys from appearing in proxy logs, and keeping redirects disabled ensures compatibility with AIOSources' forwarding contract (the Python MediaFlow Proxy forwarding endpoint follows redirects automatically and is incompatible). MediaFlow relays **API calls only**—configure a separate HTTP(S)/SOCKS5 route for **Downloads** or **Stremio playback** if file transfers must share the same exit IP.

## Stremio playback

Configure playback per debrid service and audience under **Network → Outgoing → Routing → Debrid → Stremio playback** (applies to Stremio, Nuvio, and AIOStreams):

- **Direct to player** *(default for Public)*: returns the debrid URL directly to the player.
- **Server direct / System**: streams through AIOSources using the container's connection (respecting container proxy env vars in System mode).
- **Named proxy**: relays the stream through AIOSources over a configured HTTP(S) or SOCKS5 proxy.

Admin and Trusted playback defaults to the debrid API route unless overridden (select a separate playback route if the API uses MediaFlow). Relayed playback writes nothing to disk, shares the 8 simultaneous transfer cap and max transfer duration with browser downloads, supports seeking when the file host supports range requests, and relays public HTTPS port 443 destinations only.

## Timeouts

Incoming timeouts for Stremio, Torznab, and Shared catalogs default to **25 seconds** (configurable `1–300s`, reserving up to `1s` to return clean errors before typical `30s` client timeouts). Individual sources, browser downloads, and outgoing proxy profiles maintain their own timeout controls.
