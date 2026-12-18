---
description: Show the active m9m profile, issuer, org and token expiry
allowed-tools: Bash(m9m whoami:*)
---

Run `m9m whoami` and summarise the result in one or two lines: the profile (`local`, `cloud` or a
self-hosted name), the org, and when the access token expires. If the user is not logged in,
suggest `/m9m-login`. Never print tokens.
