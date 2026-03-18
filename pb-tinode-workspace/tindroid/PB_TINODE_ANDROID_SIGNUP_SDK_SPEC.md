# Android Signup Alignment Spec For PB-Tinode

Last updated: 2026-03-18

This document is a handoff spec for another AI or engineer. The goal is to fix Android signup so it works with the current PocketBase -> Tinode bridge service instead of the legacy Tinode-native account model.

This is not a product note. This is an implementation spec.

## 1. Problem Summary

Android login was already partially aligned to the current backend:

- PocketBase password login first
- then Tinode login with `scheme=pb`

But Android signup is still broken because signup still uses the old Tinode-native account creation path.

Current broken path:

- [`SignUpFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/SignUpFragment.java)
- It still calls `tinode.createAccountBasic(...)`
- That creates a Tinode-local account using `basic`
- This is incompatible with the current backend where PocketBase is the source of truth and Tinode only accepts bridged login via `scheme=pb`

Current service contract is described in:

- [`PB_TINODE_SERVICE_INTEGRATION.md`](/root/pb-tinode-workspace/tindroid/PB_TINODE_SERVICE_INTEGRATION.md)

## 2. Current Backend Contract

Public endpoints as of 2026-03-18:

- PocketBase: `http://119.45.226.7:8090`
- Tinode: `http://119.45.226.7:6060`

Correct auth flow:

1. Create or authenticate the user in PocketBase `users`
2. Receive PocketBase auth token
3. Base64-encode PocketBase JWT bytes
4. Login to Tinode with `scheme=pb`
5. Save Tinode token for reconnect

Clients must not create end-user accounts in Tinode directly.

## 3. Current Broken Source Locations

### 3.1 Signup still uses legacy Tinode account creation

Broken file:

- [`SignUpFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/SignUpFragment.java)

Broken call:

- `tinode.createAccountBasic(...)`

Why it is wrong:

- It assumes Tinode owns user accounts
- It bypasses PocketBase auth collection `users`
- It bypasses the `pb-tinode` bridge

### 3.2 Adjacent legacy basic-auth flows still present

These are not the immediate signup blocker, but they are still misaligned and should be tracked:

- [`PasswordResetFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/PasswordResetFragment.java)
  - `requestResetSecret("basic", ...)`
  - `updateAccountBasic(...)`
- [`AccSecurityFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/AccSecurityFragment.java)
  - `updateAccountBasic(...)`

If another AI only fixes signup, these old-basic flows will still remain technical debt.

## 4. Current SDK Baseline

Relevant aligned SDK files:

- [`tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java)
- [`tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java)
- [`tinodesdk/src/main/java/co/tinode/tinodesdk/model/AuthScheme.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/model/AuthScheme.java)

Already available:

- `PocketBaseAuth.authenticateWithPasswordBlocking(...)`
- `PocketBaseAuth.encodeAccountSecret(...)`
- `PocketBaseAuth.decodeAccountSecret(...)`
- `Tinode.loginPocketBase(...)`
- `Tinode.connectAndLoginPocketBase(...)`

Missing for signup:

- PocketBase user creation helper in SDK
- optionally a higher-level `signUpAndLoginPocketBase(...)` helper in SDK

## 5. Required Architectural Decision

Signup must be changed from:

```text
Tinode createAccountBasic -> immediate Tinode login
```

to:

```text
PocketBase create users record
-> PocketBase auth-with-password
-> Tinode connect
-> Tinode login with scheme=pb
```

This change must be driven from the SDK layer first, then consumed by the app layer.

## 6. Recommended SDK Changes

### 6.1 Extend `PocketBaseAuth`

File:

- [`tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/PocketBaseAuth.java)

Add a signup request model and a create method.

Recommended SDK API:

```java
public static final class SignUpRequest {
    public final String email;
    public final String password;
    public final String passwordConfirm;
    public final String name;
    public final boolean emailVisibility;
}

static void createUserBlocking(String hostName, boolean tls, SignUpRequest req) throws Exception
```

HTTP target:

- `POST /api/collections/users/records`

Minimum JSON body:

```json
{
  "email": "user@example.com",
  "password": "secret",
  "passwordConfirm": "secret",
  "name": "Display Name",
  "emailVisibility": false
}
```

Implementation notes:

- Reuse the existing `resolveBaseUrl(...)`
- Reuse the same `HttpURLConnection` approach already used for auth
- Parse non-2xx errors and bubble up PocketBase message text
- Do not add Tinode concepts into this layer

### 6.2 Add SDK composite signup helper

File:

- [`tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java`](/root/pb-tinode-workspace/tindroid/tinodesdk/src/main/java/co/tinode/tinodesdk/Tinode.java)

Add a composite helper similar to `connectAndLoginPocketBase(...)`.

Recommended API:

```java
public PromisedReply<ServerMessage> signUpAndLoginPocketBase(
        @Nullable String hostName,
        boolean tls,
        boolean background,
        @NotNull PocketBaseAuth.SignUpRequest request
)
```

Recommended algorithm:

1. `PocketBaseAuth.createUserBlocking(...)`
2. `PocketBaseAuth.authenticateWithPasswordBlocking(...)`
3. `connect(hostName, tls, background)`
4. `loginPocketBase(pbJwt)`
5. resolve with Tinode login ctrl message

This keeps app code thin and keeps the bridge contract in the SDK.

### 6.3 Error mapping

Map PocketBase create failures cleanly:

- duplicate email
- invalid email
- password too short
- password confirmation mismatch

Do not return generic `action_failed` for all signup errors if the SDK can preserve server message text.

## 7. Required App Changes

### 7.1 Rewrite `SignUpFragment`

File:

- [`app/src/main/java/co/tinode/tindroid/SignUpFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/SignUpFragment.java)

Current broken responsibilities:

- connects to Tinode before signup
- reads required credential methods from Tinode
- uploads avatar before account creation
- creates account with `createAccountBasic(...)`

Required new responsibilities:

1. Validate PB signup inputs
2. Build `PocketBaseAuth.SignUpRequest`
3. Call `tinode.signUpAndLoginPocketBase(...)`
4. On success:
   - save Android account using `PocketBaseAuth.encodeAccountSecret(...)`
   - save Tinode token
   - login success navigation

Must be removed from signup:

- `tinode.createAccountBasic(...)`
- dependence on Tinode auth validator methods for signup field selection

### 7.2 Credential fields in signup UI

Current signup UI asks for:

- login
- password
- email and/or tel depending on Tinode validators
- full name
- description
- avatar

That model no longer matches the current backend.

Recommended minimum viable signup fields:

- email
- password
- confirm password
- full name

Optional but not required for the first aligned version:

- avatar
- description
- phone

Reason:

- current PocketBase `users` collection has fields `email`, `password`, `name`, `avatar`
- the bridge currently only maps `users.name -> Tinode public.fn`
- there is no current backend proof in this workspace that signup should still be driven by Tinode credential validators

### 7.3 Do not use Tinode validator discovery for signup

Current code in `onResume()`:

- connects to Tinode
- calls `UiUtils.getRequiredCredMethods(tinode, "auth")`

This is wrong for the current signup model because signup is controlled by PocketBase `users`, not Tinode `basic` account rules.

Remove or bypass this logic for signup.

## 8. Avatar And Description Strategy

This is the most important nuance another AI could easily miss.

### 8.1 What the backend currently syncs automatically

File:

- [`pb-tinode/tinode_gateway.go`](/root/pb-tinode-workspace/pb-tinode/tinode_gateway.go)

Current mapping from PB auth record to Tinode public data is only:

- `users.name -> public.fn`

There is no evidence in the current backend that user avatar or description are automatically mirrored from PB `users` into Tinode `me`.

### 8.2 Recommended client-only strategy

Use a two-stage profile setup:

1. create user in PocketBase using email/password/name
2. login to Tinode via `scheme=pb`
3. after Tinode login succeeds:
   - upload avatar to Tinode if user selected one
   - set Tinode `me` public data using existing profile update path

This keeps signup working without requiring backend schema changes.

### 8.3 If full PB-source-of-truth profile sync is required

That is not only an Android task.

It requires backend work:

- extend PB `users` schema or related profile schema
- sync those extra fields into Tinode public data in `pb-tinode`

This is a separate project and should not block Android signup recovery.

## 9. Password Reset And Password Change Follow-up

Not required to unblock signup, but document them because they are still wrong:

### 9.1 Password reset

File:

- [`PasswordResetFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/PasswordResetFragment.java)

Current wrong flow:

- `requestResetSecret("basic", ...)`
- `updateAccountBasic(...)`

This still assumes Tinode owns the password.

### 9.2 Change password

File:

- [`AccSecurityFragment.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/AccSecurityFragment.java)

Current wrong flow:

- `updateAccountBasic(...)`

This must eventually be migrated to PocketBase password update APIs, not Tinode `basic`.

## 10. Acceptance Criteria

Another AI's implementation is correct only if all of these hold:

1. Signup no longer calls `createAccountBasic(...)`
2. A new Android signup creates a PB `users` record first
3. Signup then authenticates through PocketBase
4. Tinode login uses `scheme=pb`
5. Resulting Android account storage uses `PocketBaseAuth.encodeAccountSecret(...)`
6. Resulting Tinode reconnect still works with saved Tinode token
7. If Tinode token expires, app can still recover using saved PB credentials
8. Signup errors show PocketBase-side failures meaningfully

## 11. Recommended Verification Steps

### 11.1 Service-side checks

Verify PocketBase create works:

```bash
curl -X POST http://127.0.0.1:8090/api/collections/users/records \
  -H 'Content-Type: application/json' \
  -d '{
    "email":"new-user@example.com",
    "password":"Secret123456",
    "passwordConfirm":"Secret123456",
    "name":"New User"
  }'
```

Verify PocketBase auth works:

```bash
curl -X POST http://127.0.0.1:8090/api/collections/users/auth-with-password \
  -H 'Content-Type: application/json' \
  -d '{
    "identity":"new-user@example.com",
    "password":"Secret123456"
  }'
```

Verify Tinode `scheme=pb` works:

- use the same probing approach as in [`dev/e2e_local.sh`](/root/pb-tinode-workspace/dev/e2e_local.sh)

### 11.2 Source-level checks

Before considering the task done, grep must show no signup path still using Tinode basic account creation:

```bash
rg -n 'createAccountBasic\\(' app/src/main/java
```

And new signup path should point to SDK composite PB signup helper.

## 12. Known Runtime Gotchas

### 12.1 API key mismatch

The Android client must use the same Tinode API key as the current service.

Current value in this workspace:

- `AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K`

Current app constant:

- [`Cache.java`](/root/pb-tinode-workspace/tindroid/app/src/main/java/co/tinode/tindroid/Cache.java)

If another AI tests an old APK, it may fail before login with:

- `invalid apikey signature`
- `Missing, invalid or expired API key`

That is not a signup logic failure. That is an outdated APK or outdated constant.

### 12.2 Do not test signup with PocketBase superuser credentials

Android user login/signup must target:

- `users`

not:

- `_superusers`

### 12.3 PB-side account must actually be auth-capable

If `users/auth-with-password` fails for a fresh record in the current runtime, fix that on the PocketBase side first.

Do not blame Tinode or Android until this endpoint works:

- `POST /api/collections/users/auth-with-password`

## 13. Concrete Work Order For Another AI

Give another AI this exact ordered plan:

1. Add `PocketBaseAuth.SignUpRequest` and `createUserBlocking(...)` in SDK
2. Add `Tinode.signUpAndLoginPocketBase(...)` in SDK
3. Rewrite `SignUpFragment` to use that SDK helper
4. Remove Tinode validator-driven signup field discovery
5. Save Android account using PB secret format plus Tinode token
6. Keep avatar/description as post-login Tinode profile sync, not Tinode account creation
7. Verify service-side PB create, PB auth, and Tinode `scheme=pb` with curl
8. Only after signup works, separately fix password reset and change-password flows

## 14. Non-Goals For The Signup Fix

Do not expand the scope unless explicitly asked:

- do not redesign PB backend schema for full avatar/description source-of-truth sync
- do not fix all account-security flows before signup is working
- do not revert to Tinode `basic` just to make signup appear to work
- do not call `/_tinode/*` from the client
