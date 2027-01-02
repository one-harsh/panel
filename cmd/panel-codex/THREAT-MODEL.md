# Codex companion threat model

`panel-codex` runs Panel's personas through Codex's App Server, on the operator's ChatGPT sign-in. Codex is a coding agent: on its own it can run commands, edit files and use whatever the operator has connected to it. This covers keeping that out of a review. [Panel's threat model](../../THREAT-MODEL.md) covers the rest.

```text
The change (untrusted) ──▶ Panel ──▶ panel-codex ──▶ Codex App Server ──▶ OpenAI
                             ▲                        holds the sign-in
                             └── calls to Panel's tools only
```

Codex is trusted to do what it says it does. So are the operator's machine and `PATH`. The model's answers are not trusted.

| | Threat | What is done | What remains |
|---|---|---|---|
| C-01 | Text in the change talks Codex into running a command, reading the operator's files or using a connected service | Codex starts each persona with Panel's tools alone, no access to the machine, and no way to ask for more. Panel runs those tools itself. A Codex that does not confirm this is refused, and one that asks for anything else is stopped | Codex enforces this, and Panel cannot see inside it. Keep Codex up to date |
| C-02 | The operator's own Codex instructions change the review | They are left out in the same way | |
| C-03 | The sign-in is stolen or misused | Panel never reads it. `panel-codex` gets only `HOME` and `PATH`, so none of Panel's keys reach Codex | Any program of the same user can read it. It is a personal account, so use it on your own machine only, never in CI or a hosted service |
| C-04 | Another program named `codex` runs in its place | | It is found through `PATH`, and would have the sign-in and the code. Keep folders that others can write to out of `PATH` |
| C-05 | Private code leaks | Codex is asked not to save the conversation, and its errors go to Panel's log, never into a review | OpenAI receives the code, under the terms and data settings of that ChatGPT account |
| C-06 | A change uses up the plan | Panel's limits on tokens and time apply, and it stops Codex when they are reached | Usage is reported late, so a review can go over. The plan's own limits are shared with everything else the account does |
