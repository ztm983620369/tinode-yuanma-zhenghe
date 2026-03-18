# PB-Tinode Current Service Integration

Last updated: 2026-03-18

This document explains how this Android client was changed to work with the current PocketBase + Tinode bridge service in `/root/pb-tinode-workspace`.

## 1. Current service layout

As of 2026-03-18, the public endpoints used by this workspace are:

- PocketBase: `http://119.45.226.7:8090`
- Tinode: `http://119.45.226.7:6060`

The authentication chain is not the legacy Tinode `basic` flow anymore. The correct flow is:

1. Login to PocketBase first.
2. Receive a PocketBase auth token (JWT).
3. Login to Tinode with `scheme=pb`.
4. Let the server-side `pb-tinode` bridge resolve or create the Tinode user.

Clients must not call `/_tinode/*` endpoints directly. Those endpoints are for Tinode server to call PocketBase internally.

## 2. Protocol rules

### 2.1 PocketBase login

Client login starts with:

- `POST /api/collections/users/auth-with-password`

Request body:

```json
{
  "identity": "user@example.com",
  "password": "secret"
}
```

Successful response includes:

- `token`: PocketBase JWT

### 2.2 Tinode login

After PocketBase login succeeds:

- Tinode login scheme must be `pb`
- Tinode login secret must be `base64(pbJwt.bytes)`

Equivalent logical payload:

```json
{
  "login": {
    "scheme": "pb",
    "secret": "<base64 of PocketBase JWT bytes>"
  }
}
```

Do not use `loginBasic(...)` against the current service for normal user sign-in.

## 3. What changed in this repo

The integration was pushed down to the SDK layer so app code does not assemble the whole PocketBase -> Tinode chain manually.

### 3.1 SDK changes

Files:

- `tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java`
- `tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java`
- `tinodesdk/src/main/java/co/tinode/tinodesdk/model/AuthScheme.java`
- `tinodesdk/src/main/java/co/tinode/tinodesdk/model/MsgClientLogin.java`

Key additions:

- `AuthScheme.LOGIN_PB`
- `AuthScheme.encodePocketBaseToken(...)`
- `Tinode.loginPocketBase(...)`
- `Tinode.connectAndLoginPocketBase(...)`
- SDK-side helper for PocketBase password login and local credential encoding/decoding

### 3.2 App changes

Files:

- `app/src/main/java/co/tinode/tindroid/LoginFragment.java`
- `app/src/main/java/co/tinode/tindroid/TindroidApp.java`
- `app/src/main/java/co/tinode/tindroid/UiUtils.java`
- `app/src/main/res/xml/network_security_config.xml`
- `app/build.gradle`

Current app behavior:

- Login page calls `Tinode.connectAndLoginPocketBase(...)`
- On successful login, app stores:
  - Tinode token for fast reconnect
  - encoded PocketBase credentials for fallback re-auth
- On cold start:
  - app tries Tinode token first
  - if Tinode token is invalid or expired, app falls back to PocketBase password login and re-enters Tinode with `scheme=pb`
- Current default Tinode host is `119.45.226.7:6060`
- Cleartext `http/ws` is allowed because the current service is not running behind TLS

## 4. How to adapt another client

If another Android client or another Tinode-based client wants to work with the same service, follow this order.

### Option A: Android client using this SDK

Use the SDK entrypoint directly:

```java
tinode.connectAndLoginPocketBase(
        "119.45.226.7:6060",
        false,
        false,
        identity,
        password
);
```

Then persist:

- Tinode token returned by Tinode
- PocketBase credentials if you want token-expiry fallback behavior

### Option B: Non-Android or custom client

Implement the same algorithm:

1. Call PocketBase `users/auth-with-password`.
2. Read `token` from the PocketBase response.
3. Base64-encode the JWT bytes.
4. Send Tinode login with `scheme=pb`.
5. Save Tinode token returned by Tinode for reconnect.

Pseudocode:

```text
pbJwt = pocketbaseAuth(identity, password).token
pbSecret = base64(pbJwt.bytes)

tinode.connect("119.45.226.7:6060", tls=false)
tinode.login(scheme="pb", secret=pbSecret)
```

## 5. What not to do

Do not do these against the current service unless you are intentionally restoring legacy behavior:

- Do not use Tinode `basic` as the primary end-user login flow
- Do not expose or call `/_tinode/auth`, `/_tinode/link`, `/_tinode/rtagns` from clients
- Do not assume PocketBase and Tinode share the same token format
- Do not wire signup/reset screens to old Tinode account endpoints and expect them to work with the bridge

## 6. Local persistence format used by this Android app

This app stores PocketBase credentials in Android Account password storage using:

- format: `pb-basic:<base64(identity:password)>`

This is only a local fallback format for this app. It is not a server protocol.

## 7. Relevant code references

Primary integration points:

- `app/src/main/java/co/tinode/tindroid/LoginFragment.java`
- `app/src/main/java/co/tinode/tindroid/TindroidApp.java`
- `tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java`
- `tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java`

Workspace-level backend references:

- `/root/pb-tinode-workspace/SESSION_HANDOFF.md`
- `/root/pb-tinode-workspace/INTEGRATION.md`

## 8. If the service changes later

If the service is later moved behind TLS or domain names, update at least:

- `app/build.gradle`
- `network_security_config.xml`
- any hard-coded host defaults in your client

If the allowed auth collection changes from `users` to another PocketBase auth collection, update the PocketBase login endpoint accordingly.
