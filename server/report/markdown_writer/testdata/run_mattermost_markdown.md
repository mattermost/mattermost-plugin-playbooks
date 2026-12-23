# Database outage \#42

## Executive summary

Paged `@alice` and `@ghost` in ~ops and ~secret-room. :rocket: :heart: :party-parrot: :legacy: :nope:

See https://chat.example.com/ops/pl/p1p1p1p1p1p1p1p1p1p1p1p1p1 and https://chat.example.com/ops/pl/h1h1h1h1h1h1h1h1h1h1h1h1h1.

![error graph](https://chat.example.com/api/v4/files/f1f1f1f1f1f1f1f1f1f1f1f1f1/preview) ![hidden](/api/v4/files/g1g1g1g1g1g1g1g1g1g1g1g1g1) ![remote](https://images.example.org/tracker.png)

**Time to detect**: 3m 0s  ·  **Cost**: 12345  ·  **Customers affected**: 7  ·  **Time to escalate**: 0s

**Run details**

- **Status**: Finished
- **Started**: November 14, 2023, 10:13 PM UTC
- **Ended**: November 15, 2023, 12:28 AM UTC
- **Owner**: Alice Admin
- **Participants**: Alice Admin, Bob Builder, Carol Chen
- **Severity**: Sev 2
- **Users affected**: Alfred Morrison (Marketing), Jane Smith (Sales)
- **Responders**: Bob Builder, Carol Chen
- **Detected**: November 14, 2023
- **Customer ticket**: Not set
- **Channel**: [Database outage (42)](https://chat.example.com/ops/channels/database-outage-42)
- **Playbook**: [Sev1 \*Incident\* Response](https://chat.example.com/playbooks/playbooks/pb1)

## Status updates

### Alice Admin · November 14, 2023, 10:18 PM UTC

Investigating. cc `@here`

### Bob Builder · November 14, 2023, 10:58 PM UTC

Mitigated; **monitoring**.

### Carol Chen · November 15, 2023, 12:13 AM UTC

_No message._

## Timeline

- **November 14, 2023, 10:13 PM UTC** · Run started by Alice Admin
- **November 14, 2023, 10:14 PM UTC** · Alice Admin added `@carol` to the run
- **November 14, 2023, 10:15 PM UTC** · Alice Admin set Severity to Sev 2
- **November 14, 2023, 10:23 PM UTC** · Alice Admin checked off checklist item "Page on-call"
- **November 14, 2023, 10:24 PM UTC** · Bob Builder skipped a checklist item
- **November 14, 2023, 10:33 PM UTC** · Assignee Changed
  - Alice Admin changed assignee of checklist item **Notify stakeholders** from **No Assignee** to `@bob`
- **November 14, 2023, 10:58 PM UTC** · Bob Builder posted a status update
- **November 14, 2023, 11:13 PM UTC** · Owner changed from `@alice` to `@bob`
- **November 14, 2023, 11:43 PM UTC** · Timeline event
- **November 15, 2023, 12:28 AM UTC** · Run finished by Alice Admin

## Retrospective

## What went well
- Quick paging

**Metrics**

- **Time to detect**: 3m 0s
  Measured from
  alert to ack
- **Cost**: 12345
- **Customers affected**: 7
- **Time to resolve**: not set
- **Time to escalate**: 0s

## Task outline

### Initial response (2/4 · 50%)

- [x] Page on-call
  *(Assigned to Alice Admin · Checked off by Alice Admin on November 14, 2023, 10:23 PM UTC)*
- ~~Open war room~~
  *(Skipped on November 14, 2023, 10:24 PM UTC)*
- [ ] Notify **stakeholders**
  *(Assigned to Bob Builder · Due: November 14, 2023, 11:13 PM UTC)*
- [ ] Postmortem doc
  *(Unassigned · Due: November 16, 2023, 12:13 AM UTC · `/postmortem create`)*

    Write it up.
    Share with `@carol`.

### Checklist 2 (0/0 · 0%)

_No tasks._

### Wrap-up (1/1 · 100%)

- [x] Close incident
  *(Assigned to Carol Chen · Checked off by Bob Builder on November 15, 2023, 12:13 AM UTC)*

## Timing

**Run duration**: 2h 15m  ·  **Time blocked**: 20m 0s (While any task was blocked)  ·  **Blocked tasks**: 0

**Timing metrics**

| Metric | Target | Measured | Result |
| --- | --- | --- | --- |
| Time to acknowledge (MTTA) | 15m 0s | 10m 0s | Met target |
| Time to resolve (MTTR) | 2h 0m | 2h 0m | Missed target · reopened |
| Time to retro | \- | \- | Not started |

**Task timing**

| Task | Started | Finished | Took | Blocked |
| --- | --- | --- | --- | --- |
| Page on-call | November 14, 2023, 10:15 PM UTC | November 14, 2023, 10:23 PM UTC | 8m 0s | \- |
| Notify stakeholders | November 14, 2023, 10:25 PM UTC | \- | \- | Once, 20m 0s |
| Close incident | November 14, 2023, 11:13 PM UTC | November 15, 2023, 12:13 AM UTC · reopened | 1h 0m | \- |

## Timeline integrity

**Verified: no timeline event was changed, removed or reordered after it was recorded.**

- **Verified**: November 15, 2023, 1:13 AM UTC
- **Verified events**: 10
- **Events recorded before integrity checks**: 0
- **Events removed from the timeline**: 0
- **Recorded chain heads**: 2 checked, 0 mismatched
- **Chain head**: \#10 · 9f2c4e1b7a3d5f60c8e2b4a6d1f3e5c7a9b0d2f4e6c8a1b3d5f7e9c0a2b4d6f8

**Recorded chain heads**

| When | Recorded at | By | Chain head |
| --- | --- | --- | --- |
| November 14, 2023, 10:58 PM UTC | Status update | Bob Builder | \#6 · 4b7e1c9a2d5f8e3b6c0a1d4f7e2b5c8a9d3f6e1b4c7a0d2f5e8b1c4a7d0e3f6b |
| November 15, 2023, 12:28 AM UTC | Run finished | Alice Admin | \#10 · 9f2c4e1b7a3d5f60c8e2b4a6d1f3e5c7a9b0d2f4e6c8a1b3d5f7e9c0a2b4d6f8 |

_Each timeline event is hashed together with the one before it, and the chain head is written to the server audit log at every status update, when the run finishes and when the retrospective is published. The SHA-256 of this file is written to the audit log when it is exported, so a copy can be checked against the server._

## Chat history

> **Alice Admin** · November 14, 2023, 10:15 PM UTC
> Thanks `@bob`! :tada:
> *Attachments: runbook.pdf (2.0 MB), metrics.csv (900 B), capture.mp4 (12.0 MB), notes*

## What this report covers

- **Included**: Executive summary, Status updates, Timeline, Retrospective, Task outline, Timing, Timeline integrity, Chat history

- 4 attached files are listed by name; their contents are not included.
- 2 system messages, such as users joining the channel, are left out of the chat history.
- 1 message was edited; only its latest version is shown.
- 3 mentions, links, emoji and images are shown as written; there were too many to look up.
- 1 task hidden by a condition is left out.

---

_Generated November 15, 2023, 1:13 AM UTC._
