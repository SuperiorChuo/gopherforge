# Tickets

The **ticket service** manages the full ticket lifecycle: creation, assignment, resolution and SLA tracking.

Escalation batches only include overdue tickets with an enabled policy and a recipient. Workers recheck the status and deadline before assigning a ticket, so closing, postponing or escalating it prevents a duplicate assignment.

## Capabilities

- **Tickets**: create / assign / transition / close with title, priority, source and linked business objects.
- **SLA**: response / resolution targets with overdue marking.
- **Event stream**: every state change, note and action is recorded (events).
- **Statistics**: ticket rollups by status / owner / period and dashboard views.
- **Data scopes**: self / department / all, tenant-isolated.

## Boundaries

- 🧪 Experimental line: APIs and schemas may still change.
