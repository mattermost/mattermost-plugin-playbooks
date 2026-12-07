# Database outage \#42

## Executive summary

Primary DB failed over. **Resolved** by `@alice`.

- Replica promoted
- Traffic drained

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

## What this report covers

- **Included**: Executive summary, Status updates, Task outline
- **Not included**: Timeline, Retrospective, Timing, Timeline integrity, Chat history

- 1 task hidden by a condition is left out.

---

_Generated November 15, 2023, 1:13 AM UTC._
