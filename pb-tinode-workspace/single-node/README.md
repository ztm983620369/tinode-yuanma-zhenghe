# Single-node control directory

This directory is the single-machine control surface for the PocketBase + Tinode stack.

Operational files are kept here:

- `env.sh` : deployment variables
- `start.sh` : compile and start public services
- `stop.sh` : stop services
- `e2e.sh` : local end-to-end verification
- `runtime/` : generated configs, logs, pid files, PocketBase data

The integration middleware itself lives here:

- `/root/pb-tinode-workspace/pb-tinode/tinode_gateway.go`

That file implements the PocketBase-side Tinode REST authenticator endpoints:

- `/_tinode/auth`
- `/_tinode/link`
- `/_tinode/rtagns`

It also implements a superuser-only Tinode ACL control plane (PocketBase -> Tinode):

- `/api/tinode/topics`
- `/api/tinode/topics/{topic}/members`

## What is manageable in the web panel now

PocketBase now auto-creates and maintains the collection:

- `tinode_links`

You can open it in the PocketBase dashboard under:

- `Collections` -> `tinode_links`

This collection is the visible bridge between PocketBase auth users and Tinode users.

Fields:

- `pb_collection_name` : PocketBase auth collection name, for example `users`
- `pb_identity` : PocketBase user identity, usually email
- `pb_record_id` : PocketBase record id
- `pb_is_superuser` : whether the linked PB user is a superuser
- `tinode_uid` : Tinode-side user id
- `notes` : manual admin notes

The row is created automatically on the user's first successful `PB JWT -> Tinode` login.

## Visual control plane (recommended)

For “PD side visual management”, use the built-in puppet collections:

- `tinode_topics` (topics/groups/channels)
- `tinode_members` (membership + `given_mode` permissions)
- `tinode_user_controls` (user-level `ok/susp` state control)
- `tinode_messages` (message publish log / control-plane message outbox)

Edits in the PocketBase dashboard are synchronized to Tinode via server-side record hooks.

## Tinode permissions (J/R/W/P/A/S/D) control plane

If you want the PD/PocketBase side to fully manage Tinode topic membership and access modes, use the built-in superuser API:

- `POST /api/tinode/topics` (create group/channel as the service account owner)
- `PUT /api/tinode/topics/{topic}/members` (set member `given` mode, e.g. `JRWP`)
- `DELETE /api/tinode/topics/{topic}/members` (remove member subscription)
- `GET /api/tinode/topics/{topic}/members` (list current subscriptions + `acs`)
- `POST /api/tinode/topics/{topic}/members/batch` (batch member ACL changes)
- `POST /api/tinode/topics/{topic}/members/sync` (reconcile topic members to a target set)
- `POST /api/tinode/topics/patch` (batch update topic metadata)
- `POST /api/tinode/users/state` (batch suspend/restore users)
- `POST /api/tinode/users/kick` (disconnect live sessions without changing final state)
- `POST /api/tinode/topics/delete` (batch delete topics; PB-linked topics cascade child records)

Details and examples:

- `/root/pb-tinode-workspace/INTEGRATION.md`

The source trees remain separate on purpose:

- `/root/pb-tinode-workspace/pocketbase`
- `/root/pb-tinode-workspace/tinode-chat`
- `/root/pb-tinode-workspace/pb-tinode`
- `/root/pb-tinode-workspace/tinode-webapp`
- `/root/pb-tinode-workspace/tinode-js`

This avoids forking or copying upstream code, while the entire single-machine runtime is still controlled from one place.

## Web client source alignment

The Tinode Web client is now built from local source:

- `/root/pb-tinode-workspace/tinode-webapp`

Its SDK dependency is also local source:

- `/root/pb-tinode-workspace/tinode-js`

The `tinode-webapp/package.json` dependency:

- `tinode-sdk: file:../tinode-js`

So the browser client, SDK, PocketBase bridge, and Tinode server are all source-available in this same workspace.

## Usage

Create your local env file:

```bash
cd /root/pb-tinode-workspace/single-node
cp env.example env.sh
```

Start:

```bash
cd /root/pb-tinode-workspace/single-node
bash start.sh
```

Stop:

```bash
cd /root/pb-tinode-workspace/single-node
bash stop.sh
```

One-shot verification:

```bash
cd /root/pb-tinode-workspace/single-node
bash e2e.sh
```
