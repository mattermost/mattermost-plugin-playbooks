# Database outage \#42

## Executive summary

Primary DB failed over. **Resolved** by `@alice`.

- Replica promoted
- Traffic drained

**Time to detect**: 3m 0s  ·  **Cost**: 12345  ·  **Customers affected**: 7  ·  **Time to escalate**: 0s

**Run details**

- **Status**: In Progress
- **Started**: November 14, 2023, 11:13 PM CET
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

### Alice Admin · November 14, 2023, 11:18 PM CET

Investigating. cc `@here`

### Bob Builder · November 14, 2023, 11:58 PM CET

Mitigated; **monitoring**.

### Carol Chen · November 15, 2023, 1:13 AM CET

_No message._

## Timeline

- **November 14, 2023, 11:13 PM CET** · Run started by Alice Admin
- **November 14, 2023, 11:14 PM CET** · Alice Admin added `@carol` to the run
- **November 14, 2023, 11:15 PM CET** · Alice Admin set Severity to Sev 2
- **November 14, 2023, 11:23 PM CET** · Alice Admin checked off checklist item "Page on-call"
- **November 14, 2023, 11:24 PM CET** · Bob Builder skipped a checklist item
- **November 14, 2023, 11:33 PM CET** · Assignee Changed
  - Alice Admin changed assignee of checklist item **Notify stakeholders** from **No Assignee** to `@bob`
- **November 14, 2023, 11:58 PM CET** · Bob Builder posted a status update
- **November 15, 2023, 12:13 AM CET** · Owner changed from `@alice` to `@bob`
- **November 15, 2023, 12:43 AM CET** · Timeline event
- **November 15, 2023, 1:28 AM CET** · Run finished by Alice Admin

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
  *(Assigned to Alice Admin · Checked off by Alice Admin on November 14, 2023, 11:23 PM CET)*
- ~~Open war room~~
  *(Skipped on November 14, 2023, 11:24 PM CET)*
- [ ] Notify **stakeholders**
  *(Assigned to Bob Builder · Due: November 15, 2023, 12:13 AM CET)*
- [ ] Postmortem doc
  *(Unassigned · Due: November 16, 2023, 1:13 AM CET · `/postmortem create`)*

    Write it up.
    Share with `@carol`.

### Checklist 2 (0/0 · 0%)

_No tasks._

### Wrap-up (1/1 · 100%)

- [x] Close incident
  *(Assigned to Carol Chen · Checked off by Bob Builder on November 15, 2023, 1:13 AM CET)*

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
| Page on-call | November 14, 2023, 11:15 PM CET | November 14, 2023, 11:23 PM CET | 8m 0s | \- |
| Notify stakeholders | November 14, 2023, 11:25 PM CET | \- | \- | Once, 20m 0s |
| Close incident | November 15, 2023, 12:13 AM CET | November 15, 2023, 1:13 AM CET · reopened | 1h 0m | \- |

## Timeline integrity

**Verified: no timeline event was changed, removed or reordered after it was recorded.**

- **Verified**: November 15, 2023, 2:13 AM CET
- **Verified events**: 10
- **Events recorded before integrity checks**: 0
- **Events removed from the timeline**: 0
- **Recorded chain heads**: 2 checked, 0 mismatched
- **Chain head**: \#10 · 9f2c4e1b7a3d5f60c8e2b4a6d1f3e5c7a9b0d2f4e6c8a1b3d5f7e9c0a2b4d6f8

**Recorded chain heads**

| When | Recorded at | By | Chain head |
| --- | --- | --- | --- |
| November 14, 2023, 11:58 PM CET | Status update | Bob Builder | \#6 · 4b7e1c9a2d5f8e3b6c0a1d4f7e2b5c8a9d3f6e1b4c7a0d2f5e8b1c4a7d0e3f6b |
| November 15, 2023, 1:28 AM CET | Run finished | Alice Admin | \#10 · 9f2c4e1b7a3d5f60c8e2b4a6d1f3e5c7a9b0d2f4e6c8a1b3d5f7e9c0a2b4d6f8 |

_Each timeline event is hashed together with the one before it, and the chain head is written to the server audit log at every status update, when the run finishes and when the retrospective is published. The SHA-256 of this file is written to the audit log when it is exported, so a copy can be checked against the server._

## Chat history

> **Alice Admin** · November 14, 2023, 11:15 PM CET
> Looking into it. `@channel`
>
> **Carol Chen** · November 14, 2023, 11:17 PM CET
> Dashboards are red:
> 
> ```
> error rate 40%
> ```
> *Attachments: dashboard.png (240 KB), A file that could not be read*
>
> ↳ **Bob Builder** · November 14, 2023, 11:19 PM CET  *(reply to Alice Admin)*
> Same here.
>
> ↳ **Carol Chen** · November 14, 2023, 11:21 PM CET  *(reply to message not in transcript)*
> Following up on the earlier thread.

## What this report covers

- **Included**: Executive summary, Status updates, Timeline, Retrospective, Task outline, Timing, Timeline integrity, Chat history

- 1 attached file is listed by name; its contents are not included.
- 1 attached file could not be read.
- 2 system messages, such as users joining the channel, are left out of the chat history.
- 1 message was edited; only its latest version is shown.
- 1 task hidden by a condition is left out.

---

_Generated November 15, 2023, 2:13 AM CET._
