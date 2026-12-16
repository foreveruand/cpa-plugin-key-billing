<div align="center">
  <h1>CPA Key Billing</h1>
  <p><strong>Per-key billing, subscription quotas, and routing for <a href="https://github.com/router-for-me/CLIProxyAPI">CLIProxyAPI</a>.</strong></p>
  <p>
    <a href="https://github.com/foreveruand/cpa-plugin-key-billing/releases/latest"><img src="https://img.shields.io/github/v/release/foreveruand/cpa-plugin-key-billing?label=release" alt="Latest release"></a>
    <a href="https://github.com/foreveruand/cpa-plugin-key-billing/releases"><img src="https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/foreveruand/cpa-plugin-key-billing/badges/downloads.json" alt="Plugin package downloads"></a>
    <img src="https://img.shields.io/badge/platforms-Windows%20%7C%20macOS%20%7C%20Linux-blue" alt="Platforms: Windows, macOS, and Linux">
    <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT License"></a>
  </p>
  <p><strong>English</strong> · <a href="./README.md">简体中文</a></p>
</div>
<img src="images/example.png" alt="CPA Key Billing dashboard" width="100%" />

## Features

- Limit spending, tokens, requests, and concurrency per API key, or share quotas across keys
- Use USD or CNY pricing, long-context tiers, and reference prices from [models.dev](https://models.dev/)
- Model catalogs include locally synced capabilities and effective base rates. Override capabilities individually in the pricing editor; catalog reads work offline after sync and do not advertise a cache TTL.
- Control model and upstream credential access through routing rules
- Admin and self-service dashboards with separate usage statistics for each key

## Installation

Requires **CLIProxyAPI 8.0.44 or later** with plugin support.

Find `cpa-key-billing` in the CPAMC or CPAMP plugin store, or run the installer from the CLIProxyAPI root directory to install it into `plugins/`.

macOS / Linux:

```sh
curl -LsSf https://raw.githubusercontent.com/foreveruand/cpa-plugin-key-billing/main/install.sh | sh
```

Windows: stop CLIProxyAPI first, then run in PowerShell:

```powershell
irm https://raw.githubusercontent.com/foreveruand/cpa-plugin-key-billing/main/install.ps1 | iex
```

## Configuration

Add the following to your CLIProxyAPI configuration:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-key-billing:
      enabled: true
      priority: 100                      # Scheduling priority; higher values take precedence
      debug: false                       # Debug logging

      # Data
      state_file: "plugins/cpa-key-billing-state-v1.db"
      request_event_retention_days: 365  # History retention in days; shortening deletes older records

      # Billing
      allow_unpriced_models: false       # Admit unpriced models and record usage at zero cost
      audio_reference_prices: false      # Use separate audio rates from models.dev (CPA 8.1.21+)
      codex_fast_mode_billing: false     # Charge 2.5× for Codex requests sent upstream at the priority tier
      cny_per_usd: 7                     # CNY per USD

      # API key account view
      mask_api_key_view_emails: false    # Mask full email addresses
      allow_api_key_quota_reset: false   # Let users reset accessible Codex / Claude auth file quotas

      # Credential scheduling; applies only to requests with credential restrictions
      routing:
        strategy: "round-robin"          # round-robin, weighted-round-robin, fill-first
        session-affinity: false          # Reuse an available credential for the same session
        session-affinity-ttl: "1h"       # Idle timeout for session bindings
```

Restart CLIProxyAPI after installing or upgrading.

> [!WARNING]
> Back up `state_file` before upgrading. Restore the backup if you roll back to the previous version. Use a new data file when upgrading from v0.8.4 or earlier.

## Access

Open the plugin from the management panel or visit:

```text
http(s)://<CLIProxyAPI address>/v0/resource/plugins/cpa-key-billing/ui
```

## Billing and quotas

### API key usage query

Query a downstream API key's own requests, tokens, and costs without a management password:

```sh
curl -G "$CPA_BASE_URL/v0/resource/plugins/cpa-key-billing/usage" \
  -H "Authorization: Bearer $API_KEY" \
  --data-urlencode 'from=2026-12-01T00:00:00Z' \
  --data-urlencode 'to=2026-12-16T00:00:00Z' \
  --data-urlencode 'group_by=model'
```

`from` and `to` are RFC3339 timestamps; the interval includes the start and excludes the end. `to` defaults to now and `from` to 30 days before `to`. Future end times are capped at now and the start is capped at the request history retention cutoff. Invalid ranges or ranges entirely outside retained history return 400. The response reports the effective `from` and `to`; manually cleared or expired history is unavailable.

```json
{"data":{"from":"2026-12-01T00:00:00Z","to":"2026-12-16T00:00:00Z","requests":1,"input_tokens":100,"output_tokens":20,"total_tokens":120,"cache_read_tokens":40,"cache_write_tokens":10,"cost_usd":0.001,"models":[{"model":"example","requests":1,"input_tokens":100,"output_tokens":20,"cache_read_tokens":40,"cache_write_tokens":10,"cost_usd":0.001}]}}
```

`models` is included only for `group_by=model` and is empty when no events match. Requests include failures; input tokens include cache reads and writes, and output tokens are billed output without double-counting reasoning. `cost_usd` sums recorded event costs, converting CNY at the currently configured exchange rate, rather than repricing historical usage; unpriced requests recorded at zero cost remain zero. Keys sharing a plan still see only their own usage. Keys unknown to the plugin or deleted return 401, and responses are not cached. An optional per-model `charged_in` identifies the single original currency of nonzero charges; it is omitted for mixed currencies or zero costs.

### Model pricing

Custom prices take precedence over reference prices. Requests to unpriced models are rejected by default. Charges are deducted from the quota in the plan's currency, using `cny_per_usd` for currency conversion.

You can set separate rates for audio input, cache reads, and output. Standard rates apply when a field is blank or CPA reports no audio usage details.

### Subscription plans

A plan can have multiple quota windows combining spending, token, and request limits.

| Type | Quota allocation | Reset schedule |
| --- | --- | --- |
| Per-key schedule | Separate quota for each key | Starts with each key's first admitted request |
| Shared schedule | Separate quota for each key | All keys reset at the configured time |
| Shared quota | One pool for all bound keys | All keys reset at the configured time |

Clearing history does not reset quotas. Unbinding or deleting a member key does not refund shared quota usage.

## Routing rules

Routing rules limit which models and upstream credentials an API key can use. Select credentials individually or by category, such as "Auth Files · codex".

For each key, model rules and credential rules are merged independently. Each effective allowlist is the union of the applicable allowlists. An empty allowlist imposes no restriction, and denylists take precedence.

```mermaid
---
config:
  layout: dagre
  look: classic
  htmlLabels: false
  themeVariables:
    fontSize: "13px"
  flowchart:
    diagramPadding: 4
    nodeSpacing: 14
    rankSpacing: 13
    padding: 7
    minNodeWidth: 0
    wrappingWidth: 240
    curve: linear
---
flowchart TB
    D("Do model rules allow the model?") -- Yes --> E("Served by an allowed credential?")
    E -- Yes --> P("Allowed credential usable now?")
    P -- Yes --> U[Call the upstream provider]
    D -- No --> R1[HTTP 403]
    E -- No --> R2[HTTP 403]
    P -- No --> S[HTTP 503]
```

- A disabled credential serves no models. A credential in cooldown still counts as serving its models, so the request gets a 503.
- For keys with upstream credential restrictions, turn on `routing.session-affinity` in the plugin settings to let Codex forks and subagents reuse the parent session's credential when available. Each session can switch credentials independently.
- `/v1/models` lists only the models the key can call. The CPAMC and CPAMP management panels still see the full list.
- Credential rules apply only to credentials loaded by the current CPA instance. In CPA Home mode, the plugin cannot see the credentials distributed by Home and rejects keys with credential rules.

## Rejected requests

| Status | What to check |
| --- | --- |
| `403` | Whether the key's routing rules allow the model and an allowed credential serves it |
| `429` | Whether subscription quota or concurrency limits have been reached |
| `503` | Whether the model is priced and allowed credentials are available; check plugin logs for details |

## Acknowledgments

- [LINUX DO](https://linux.do/) community
