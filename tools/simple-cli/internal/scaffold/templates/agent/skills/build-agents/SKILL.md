---
name: build-agents
description: Designs and configures Simple AI agents, tool bindings, and task types in SCL. Use when adding or modifying an application agent.
---

# Build Agents Skill

Slug: build-agents

## Purpose

Create agents that take work off people's hands and leave people with the final judgments that need their attention. Give each kind of work only the facts and tools it needs.

## When To Use

Use this when a developer asks to create an agent, add a kind of work, or describe an agent in conversation. Use the hosted agent docs as the primary reference (`https://simple.dev/docs/llms.txt` lists every page):

- `https://simple.dev/docs/features/agents/authoring-and-build-checks/`
- `https://simple.dev/docs/features/agents/cookbook/`
- `https://simple.dev/docs/features/agents/task-life-cycle/`

## Required Context

Know the app, the person whose work is being improved, the desired outcome, the decisions that need a person, and the facts the agent must have. Read `apps/<app>/tables.scl` to name exact tables and fields, and consult `cli.md` (`https://simple.dev/docs/get-started/architecture/logic-layer/cli/`) for command flags.

## Procedure

1. Start with the person's goal. Identify what the agent can safely finish and which judgment needs a person.
2. Create the agent and its kind of work with `simple new agent` and `simple new task-type` (`--no-agent` for people-only work). Never write `70_agent_knowledge.scl`–`72_agent_links.scl` or file skeletons by hand.
3. Complete the generated persona (`Role`, `Communication Style`), playbook (`Collaboration`, `Domain Boundaries`, `Completion Voice` in `knowledge/playbook-<kind-of-work>.md`), and shape file (`records/task-types/<name>.json`). Replace every `TODO(simple):` line.
4. Make a fact list from the playbook. Every fact the agent reasons about or counts must come from a linked tool—never from memory or row-by-row prose reading.
5. For bounded table reads, link `introspect-data` and `process-data` together and name the tables and filter fields in the playbook. For `--every` interval tasks, link a tool that queries changes since the prior turn's watermark.
6. Keep tool grants minimal. Prefer a focused `@tool` Action (or human confirmation) over broad `mutate-data` access.
7. Add a skill (`simple new skill`) for multi-step procedures and a tool lesson (`simple new tool`) for each custom tool. Both require the generated `Slug:` line and all eight sections in order, written in business prose with zero scripts, GraphQL queries, or code.
8. Add free-form reference knowledge (`simple new knowledge`) for standing terms or policies the agent reads.
9. Run `simple build <app>` (and `simple lint`) and resolve every `<file>:<line>: <rule>` or `TODO(simple):` finding before deploying.

## Good Examples

- Give return work order lookup and order-field reads, naming the `orders` table and status fields in the playbook.
- Escalate policy exceptions to a person with the order facts, customer request, discrepancy, and exact decision needed.
- Store return terms as reference knowledge and multi-step approval procedures as an 8-section skill.
- Create human-only queues with `--no-agent` (shape and states only, no agent or playbook links).

## Bad Examples And Why

- Letting the agent infer current state from memory instead of calling a tool.
- Linking `mutate-data` broadly when a single-purpose Action is safer.
- Asking an agent to count records in prose rather than returning an aggregate from a tool.
- Putting GraphQL queries, scripts, or code inside a playbook, skill, or tool lesson.

## Error Recovery

If a CLI command refuses an argument, read its message and supply the missing app, agent, display name, or tool (reruns are idempotent). Fix every `TODO(simple):` marker or wiring issue reported by `simple build <app>` and rebuild until clean.

## Completion Checklist

- Persona uses the display name as `#` title followed by `Role` and `Communication Style`.
- Playbook has no `#` title and includes `Collaboration`, `Domain Boundaries`, and `Completion Voice`, naming the tool for every fact.
- Shape JSON follows `authoring-and-build-checks.md` (`_metadata` is never declared in `input`), and `states.json` maps all seven required states.
- Every skill and tool lesson keeps its `Slug:` line and all eight ordered sections.
- `simple build <app>` and `simple lint` report zero markers or wiring errors.
