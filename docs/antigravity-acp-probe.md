# Antigravity ACP: what a live `agy acp --stdio` says on the wire

One probe of `agy` 1.5.27 (`agy acp --stdio`, protocol version 1), taken before the bridge package
`internal/antigravity` is written. Every sample below is a real message from that probe, trimmed (`…`) and with
ids and paths replaced by neutral names: `<sid>` a session id (a UUID), `<workdir>` the session's working
directory, `<tier>` the account's plan name. Nothing here is a contract Antigravity documents; it is what this
build sent.

## Transport

- Newline-delimited JSON-RPC 2.0 on stdin/stdout, one object per line. stderr stayed empty in every run; the
  server writes its own log to `~/.gemini/antigravity-cli/log/acp-server-<date>_<time>-<pid>.log`.
- The agent sends requests to the client too (`session/request_permission`). Their `id` is a **string**
  (`"1"`), while the client's own ids may be numbers: a bridge must keep the two id spaces apart and echo the
  agent's id back unchanged.
- Closing stdin ends the process with exit 0.
- Many objects carry the same field twice, in camelCase and in snake_case (`loadSession`/`load_session`,
  `sessionCapabilities`/`session_capabilities`, `mcpCapabilities`/`mcp_capabilities`). Read the camelCase one.

## initialize

Request (the client said it serves no files and no terminal, so the agent uses its own tools):

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,
 "clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},
 "clientInfo":{"name":"probe","version":"0.0.1"}}}
```

Response (the snake_case duplicates left out):

```json
{"jsonrpc":"2.0","id":1,"result":{
 "protocolVersion":1,
 "agentCapabilities":{
  "loadSession":true,
  "promptCapabilities":{"image":true,"audio":true,"embeddedContext":true},
  "sessionCapabilities":{"resume":{},"close":{},"load":{},"list":{},"additionalDirectories":{},"fork":{}},
  "mcpCapabilities":{"http":true},
  "auth":{"logout":{}},
  "_meta":{"antigravity":{"tier":true,"systemPrompt":{"append":true},"autoReview":true}}},
 "agentInfo":{"name":"Antigravity ACP Server","version":"1.5.27"},
 "authMethods":[
  {"id":"oauth-personal","name":"Log in with Google","description":"…"},
  {"id":"oauth-business","name":"Log in with Gemini Enterprise","description":"…"},
  {"id":"gemini-api-key","name":"Gemini API key","description":"…"},
  {"id":"agent-platform","name":"Gemini Enterprise Agent Platform","description":"…"}]}}
```

- `_meta.antigravity.systemPrompt.append: true` is how the agent says it takes the boot text (below).
- `authMethods` is listed even when the machine is logged in; it is not a sign that a login is needed. The
  probe never called `authenticate`: the login the interactive `agy` made was used as is (the server log
  says `Auth mode is unspecified` and still serves the session).

## session/new

Request. There is **no** model or mode field in `session/new`: they are set afterwards (next sections).

```json
{"jsonrpc":"2.0","id":2,"method":"session/new","params":{
 "cwd":"<workdir>",
 "mcpServers":[],
 "_meta":{"antigravity":{"systemPrompt":{"append":"Probe rule: end every reply with the word PINEAPPLE."}}}}}
```

Response:

```json
{"jsonrpc":"2.0","id":2,"result":{
 "sessionId":"<sid>",
 "models":{"currentModelId":"gemini-4-neon-high","availableModels":[
  {"modelId":"gemini-4-neon-high","name":"Gemini 4 Neon (High)"},
  {"modelId":"gemini-4-neon-xhigh","name":"Gemini 4 Neon (XHigh)"}, …]},
 "modes":{"currentModeId":"default","availableModes":[
  {"id":"default","name":"Default","description":"Ask before edits and commands, per your permission settings."},
  {"id":"accept-edits","name":"Accept edits","description":"Approve file edits in the workspace without asking."},
  {"id":"auto","name":"Auto","description":"Approve edits and safe commands; ask before irreversible actions."},
  {"id":"plan","name":"Plan","description":"Plan carefully before executing a task."}]},
 "configOptions":[
  {"id":"model","name":"Model","category":"model","type":"select","currentValue":"gemini-4-neon",
   "options":[{"value":"gemini-4-neon","name":"Gemini 4 Neon"},{"value":"gemini-4-carbon","name":"Gemini 4 Carbon"}, …]},
  {"id":"thought_level","name":"Thinking Level","category":"thought_level","type":"select","currentValue":"high",
   "options":[{"value":"low",…},{"value":"medium",…},{"value":"high",…},{"value":"xhigh","name":"Extra"}]},
  {"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"default","options":[…]}],
 "_meta":{"antigravity":{"tier":{"name":"<tier>","id":"<tier id>","upgradeUri":"…"}}}}}
```

- The append text reached the model: every reply in that session ended with `PINEAPPLE`, and the model's
  thought text called it a "hidden system directive". The boot text is not shown to the client and is not
  replayed by `session/load`.
- Two model namings live side by side. `models.availableModels` (20 ids in this build) joins family and
  thinking level in one id (`gemini-4-neon-high`, `claude-opus-5-5-low`, …); `configOptions` splits them into
  `model` (`gemini-4-neon`, 8 families including `gemini-pro-orchestrator*`, `claude-opus-5-5`,
  `claude-sonnet-5-5`) and `thought_level` (`low|medium|high|xhigh`). The combined id is what
  `session/set_model` takes.
- `_meta.antigravity.tier` is the account's plan; the bridge should not print it to a public log.
- Right after the response the agent sends two notifications, unasked:

```json
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"<sid>","update":{
 "sessionUpdate":"available_commands_update","availableCommands":[
  {"name":"goal","description":"Run until the specified goal is completely finished."},
  {"name":"compact","description":"Compact the conversation now (summarize history to free up the context window)."}, …]}}}
{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"<sid>","update":{
 "sessionUpdate":"usage_update","used":0,"size":1048576}}}
```

  The command names seen: `goal compact schedule browser plan grill-me teamwork learn boost agy-customizations
  antigravity-guide run-workflow swarm`, plus every skill found in the workspace (a test skill in
  `<workdir>/.agents/skills/<name>/SKILL.md` showed up by its `name`).

## session/set_mode, session/set_model

```json
{"jsonrpc":"2.0","id":3,"method":"session/set_mode","params":{"sessionId":"<sid>","modeId":"default"}}
{"jsonrpc":"2.0","id":3,"result":{}}
{"jsonrpc":"2.0","id":4,"method":"session/set_model","params":{"sessionId":"<sid>","modelId":"gemini-4-neon-high"}}
{"jsonrpc":"2.0","id":4,"result":{}}
```

After `set_model` the agent sends a `config_option_update` with the whole `configOptions` array as it now
stands (`{"sessionUpdate":"config_option_update","configOptions":[…]}`) and repeats
`available_commands_update`. `session/set_config_option` was not tried.

## session/prompt and session/update

Request:

```json
{"jsonrpc":"2.0","id":5,"method":"session/prompt","params":{"sessionId":"<sid>",
 "prompt":[{"type":"text","text":"Run the shell command `echo probe-ok` in the terminal, then reply with its output only."}]}}
```

Notifications in the order they came (all `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"<sid>","update":…}}`;
only `update` shown):

```json
{"sessionUpdate":"session_info_update","title":"Run Shell Command Probe-ok"}
{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Initial hypothesis assumes …\n\n"}}
{"sessionUpdate":"usage_update","used":9432,"size":1048576}
{"sessionUpdate":"tool_call","toolCallId":"call_14730144232898433890","name":"run_command",
 "args":{"CommandLine":"echo probe-ok","WaitMsBeforeAsync":5000,"toolSummary":"Run echo probe-ok"},
 "status":"in_progress","kind":"execute","title":"echo probe-ok","rawInput":{…same as args…}}
{"sessionUpdate":"tool_call_update","toolCallId":"call_14730144232898433890", …,"status":"pending"}
```

then the permission request (next section), then:

```json
{"sessionUpdate":"tool_call_update","toolCallId":"call_14730144232898433890", …,"status":"in_progress"}
{"sessionUpdate":"tool_call_update","toolCallId":"call_14730144232898433890", …,"status":"completed",
 "rawOutput":{"output":"Command exited with code 0.\n\nCommand output:\nprobe-ok\r\n","exit_code":0},
 "content":[{"type":"content","content":{"type":"text","text":"Command exited with code 0.\n\nCommand output:\nprobe-ok\r\n"}}]}
{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"probe-ok\n"}}
{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"PINEAPPLE"}}
{"sessionUpdate":"usage_update","used":9550,"size":1048576}
```

and the response, which ends the turn:

```json
{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn","usage":{
 "inputTokens":11680,"outputTokens":263,"cachedReadTokens":7039,"cachedWriteTokens":0,
 "thoughtTokens":212,"totalTokens":18982}}}
```

- Every tool update repeats the whole call (`name`, `args`, `rawInput`, `kind`, `title`), not a diff. Besides
  the ACP fields (`kind`, `title`, `rawInput`, `rawOutput`, `content`) the agent adds its own `name` and `args`.
- Command output comes with `\r\n` line ends (a pty), and the text is wrapped in
  `Command exited with code N.\n\nCommand output:\n…`.
- Thought text arrives as `agent_thought_chunk`; the answer as `agent_message_chunk` pieces.

### Usage and tokens (for stage 3)

Yes, tokens come back, in two places:

- The `session/prompt` result carries `usage` for the turn: `inputTokens`, `outputTokens`, `cachedReadTokens`,
  `cachedWriteTokens`, `thoughtTokens`, `totalTokens`. In the samples `totalTokens` is not the sum of the
  others (`11680+263+7039+212 = 19194`, reported `18982`), so take `totalTokens` as given and do not recompute it.
- A second probe settled what the counts hold. One turn on `gemini-4-neon-high` that thought, then answered one
  word, came back with `inputTokens` 9430, `outputTokens` 862, `thoughtTokens` 860, `totalTokens` 10292; the next
  turn `inputTokens` 3154, `cachedReadTokens` 7216, `outputTokens` 23, `totalTokens` 10393. So `outputTokens`
  holds the thinking, `inputTokens` leaves the cache reads out, and `totalTokens` is input + cache reads + output
  (which is also how the first sample adds up). The counts are the turn's own, not the session's running total,
  and the transcript's per-step counts were the same numbers. A `claude-sonnet-5-5-low` session came back in the
  same shape (`thoughtTokens` 0, `cachedWriteTokens` 0).
- `usage_update` notifications carry the context window: `used` (tokens now in the context) and `size`
  (1048576 for this model). They come before and after tool calls and after the answer; `used` after the turn
  equalled the turn's `totalTokens` on a resumed session's turn (9944 and 9944) but not on the first turn of
  a new session (9550 against 18982), so the two are not interchangeable.
- The agent's own transcript (below) also logs `input_tokens`, `cache_read_tokens` and `output_tokens` per
  model step, with the model id.

No cost or money field was seen.

## Permission requests

The agent asks the client, as a request with a string id, after it has announced the tool call as `pending`:

```json
{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"<sid>",
 "toolCall":{"sessionUpdate":"tool_call","toolCallId":"call_14730144232898433890","name":"run_command",
  "args":{"CommandLine":"echo probe-ok",…},"status":"pending","kind":"execute","title":"echo probe-ok","rawInput":{…}},
 "options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},
            {"optionId":"deny","name":"Deny","kind":"reject_once"}]}}
```

Answer that was accepted (the tool ran 2 ms later):

```json
{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"selected","optionId":"allow"}}}
```

- Only two options were offered for a shell command in mode `default`: `allow` (`allow_once`) and `deny`
  (`reject_once`); no "always" option. A deny and a `{"outcome":{"outcome":"cancelled"}}` answer were not
  tried.
- The client does not see the request until it reads it: the turn waits on the answer.

## session/load, session/resume, session/list, session/close

A session is found by its id alone, from any process and any `cwd`; agy keeps all sessions in one store per
user (next section), not in the working directory.

`session/load` (a new `agy acp` process, after the first one had exited) replays the history as
notifications **before** its response, then sends the same post-response notifications as `session/new`:

```json
{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"<sid>","cwd":"<workdir>","mcpServers":[]}}
{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Run the shell command `echo probe-ok` …"}}
{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Initial hypothesis assumes …"}}
{"sessionUpdate":"tool_call","toolCallId":"call_14730144232898433890", …,"status":"completed","rawOutput":{…}}
{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"probe-ok\nPINEAPPLE"}}
{"jsonrpc":"2.0","id":2,"result":{"sessionId":"<sid>","models":{…},"modes":{…},"configOptions":[…],"_meta":{…}}}
{"sessionUpdate":"available_commands_update", …}
{"sessionUpdate":"usage_update","used":9550,"size":1048576}
{"sessionUpdate":"session_info_update","title":"Run Shell Command Probe-ok"}
```

The replay folds each reply into one chunk and each tool call into one `tool_call` in its final state; it
does not replay permission requests or the boot text. A load with a different `cwd` than the session's
worked the same way, history included.

`session/resume` takes the same params, answers with the same result shape and **replays nothing** (only
`available_commands_update` and `session_info_update` follow). It accepts `_meta.antigravity.systemPrompt.append`
too, and the new text applies from the next turn: a session started with "end with PINEAPPLE", resumed with
"end with MANGO instead of any earlier word", answered `ok\nMANGO`. Whether the old append is dropped or both
are kept cannot be told from this probe (the new text said to replace the old word). So the bridge can send
the boot text again on every resume.

```json
{"jsonrpc":"2.0","id":2,"method":"session/resume","params":{"sessionId":"<sid>","cwd":"<workdir>","mcpServers":[],
 "_meta":{"antigravity":{"systemPrompt":{"append":"Probe rule 2: end every reply with the word MANGO instead of any earlier word."}}}}}
```

An unknown id:

```json
{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"Session not found: 00000000-0000-4000-8000-000000000000"}}
```

`session/list` with a `cwd` returned **every** session of the user, also those of other directories (the
user's own interactive sessions included), each as
`{"sessionId":"<sid>","cwd":"<dir>","title":"…","updatedAt":"2026-01-01T00:00:00Z"}`: the `cwd` param does not
filter in this build, so the bridge filters by `cwd` itself and never shows other sessions' titles.

`session/close` → `{"result":{}}`; the session stays loadable after it. `session/cancel` and `session/fork`
were not tried.

## Where agy keeps a session

Under `~/.gemini/antigravity-cli/` (the `--gemini-dir` and `--app-data-dir` flags move it), keyed by the
session id; nothing is written into the working directory:

- `conversations/<sid>.db` — SQLite, the conversation itself;
- `annotations/<sid>.pbtxt` — text proto, e.g. `title:"Run Shell Command Probe-ok"`;
- `brain/<sid>/` — `scratch/`, `.user_uploaded/`, `.system_generated/steps/` and
  `.system_generated/logs/transcript.jsonl` (+ `transcript_full.jsonl`, `chunks/`): one JSON object per step,
  e.g. `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","model":"gemini-4-neon-high",
  "input_tokens":9251,"cache_read_tokens":0,"output_tokens":181,"thinking":"…","tool_calls":[…]}`;
- shared files the session also touches: `conversation_summaries.db`, `history.jsonl`, `implicit/*.pb`,
  `log/acp-server-*.log`.

## --include-default-customizations=false

In this build it cut **nothing the probe could see**. Three runs each way, in one workspace that held a test
skill under `<workdir>/.agents/skills/`: one listing commands, one asking the model, and one with
`--gemini-dir` pointing at a scratch directory whose `config/skills/` held another test skill:

- `available_commands_update` was the same list with and without the flag: the built-in skills
  (`agy-customizations`, `antigravity-guide`, `run-workflow`, `swarm`), the global `config/` skill and the
  workspace skill all stayed;
- asked to list its skills and rules, the model named the same set both times (`agy-customizations,
  antigravity-guide, conversations, probe-skill, run-workflow, swarm_monitor, swarm_pane` and the append rule);
- `initialize` and `session/new` results did not change.

So it neither cuts `~/.gemini/config/` nor the built-ins as seen over ACP 1.5.27. A role that must not see
the user's global customizations needs its own `--gemini-dir` instead: a scratch `--gemini-dir` kept the
login (`session/new` still reported the account's tier, so the login is not stored under that directory) and
read only its own `config/`, but it also moves the session store
(previous section) into that directory.

## --sandbox

- `initialize` and `session/new` look the same.
- The shell tool's arguments gain a field: `"args":{"BypassSandbox":false,"CommandLine":"…",…}`. The
  permission request is the same as without the sandbox (`allow`/`deny`).
- Inside it, one command `echo probe-ok; wc -l < /etc/hosts; touch ../outside-probe.txt && echo wrote-outside;
  curl … https://example.com` gave `probe-ok`, a line count, `wrote-outside` and `000`: reading outside the
  workspace and writing to its parent directory (a temp dir) worked, the network did not (the same `curl`
  outside agy returned `200`). The command still exited 0, so a blocked network shows only in the output, not
  as a failure on the wire. Writes elsewhere (the home directory) were not tried.
- `BypassSandbox` suggests the model can ask to run a command outside the sandbox; such a request was not seen.

## Hooks (`.agents/hooks.json`)

A second probe of the same build (`agy` 1.5.27, `agy acp --stdio`, a scratch `--gemini-dir` and a scratch
workspace, both removed after) ran sessions whose workspace held `<workdir>/.agents/hooks.json`. agy's own
guide for it is `~/.gemini/antigravity-cli/builtin/skills/agy-customizations/docs/hooks.md`; what the wire
showed matches it, with the differences marked below.

**Where it is read.** An ACP session honours the hooks file of its `cwd`'s `.agents/` (the global one is
`<gemini-dir>/config/hooks.json`). A `.agents/hooks.json` that is a **symlink** to a real file was not read at
all: no hook ran and agy's log said nothing. A regular file with the same bytes ran every hook. A session
resumed in a new `agy acp` process (`session/resume`, then a prompt that ran a command) ran its `PreToolUse`
hook too.

**Shape.** One object; each top-level key is a hook's name (free text, e.g. `"probe"`), its value the events
it handles, each an array:

```json
{"probe": {
  "SessionStart":   [{"type": "command", "command": "<cmd>", "timeout": 20}],
  "PreInvocation":  [{"command": "<cmd>"}],
  "PreToolUse":     [{"matcher": "run_command", "hooks": [{"command": "<cmd>"}]}],
  "PostToolUse":    [{"matcher": "read_file|run_command", "hooks": [{"command": "<cmd>"}]}],
  "PostInvocation": [{"command": "<cmd>"}],
  "Stop":           [{"command": "<cmd>"}]
}}
```

- `PreToolUse` and `PostToolUse` take groups (`matcher`, a regular expression over the tool name, `*` or
  empty for all; `hooks`, the handlers); the other events take the handlers directly.
- A handler is `{"type": "command", "command", "timeout"}`; `type` defaults to `command`, `timeout` (seconds) to
  30. The command runs under `sh -c` with **the folder holding `hooks.json` as its working directory**
  (`<workdir>/.agents`), not the session's `cwd`; its environment is the `agy acp` process's, plus
  `ANTIGRAVITY_CONVERSATION_ID`.
- Events agy does not have (`SessionEnd`, `UserPromptSubmit`, `Notification`, put in the same file) never ran
  and did not stop the others from running: they are left out without a word.
- `SessionStart` ran once, before the first model call of a new session; after a `session/resume` (in a new
  process) and a prompt it did **not** run. `PreInvocation` ran before every model call (`invocationNum` 0, 1,
  2, …), `PostInvocation` after each; `Stop` when the turn ended.

**Tool names and arguments** (`toolCall.name`, `toolCall.args`), as one turn used them:

| agy tool | arguments seen |
|---|---|
| `run_command` | `CommandLine`, `WaitMsBeforeAsync`, `toolSummary` (`BypassSandbox` under `--sandbox`) |
| `read_file` | `Path` |
| `write_file` | `Path`, `Content` |
| `edit_file` | `Path`, `Target`, `Replacement` |

**Input** (stdin, camelCase JSON). Every event: `conversationId`, `rootConversationId`, `cwd` (the session's),
`workspacePaths`, `transcriptPath` (`<gemini-dir>/antigravity-cli/brain/<sid>/.system_generated/logs/transcript_full.jsonl`),
`artifactDirectoryPath`, `modelName`, `hookEventName`, and once there is a prompt `lastUserInput`. Then per event:

- `PreToolUse`: `stepIdx`, `toolCall` (`{"id", "name", "args"}`).
- `PostToolUse`: the same plus `error` (`""` when it worked) and **`result`**, the tool's output text (the guide
  says the hook does not get it; this build sends it). A tool a `PreToolUse` hook denied gets no `PostToolUse`.
- `PreInvocation`, `PostInvocation`: `invocationNum`, `initialNumSteps`.
- `Stop`: `executionNum`, `terminationReason` (`NO_TOOL_CALL` for a normal end), `fullyIdle`, `error`,
  `continuationActive`.

**Output** (stdout, read strictly as protojson; what each answer did):

- `PreToolUse` `{"decision": "deny", "reason": "…"}`: the call failed with `tool call denied by pre-tool hook:
  …` and the model saw that text. **`{}` denied the call too** (empty reason). No output at all, or output that
  is not valid JSON, let the call go on as without the hook (agy logs `failed to unmarshal result`).
  `"allow"` did not spare a `session/request_permission` (one was still sent for `write_file`), and `"ask"`
  added none (`read_file` ran without one): over ACP neither changes the permission flow.
- `PreToolUse` `{"decision": "allow", "overwrite": {"CommandLine": "echo rewritten"}}`: the rewritten command
  ran; its output began `A pre-tool hook changed the arguments of this tool call before it ran. Changed:
  CommandLine.`
- A `PreToolUse` hook that wrote to stderr and **exited 2** (Claude Code's way to block) did not block: the
  command ran. A non-zero exit is a failed hook, and a failed hook fails open.
- `PostToolUse` `{"overwriteResult": "<result>\nHOOK-NOTE"}`: the model got that text as the tool's output.
- `SessionStart` and `PreInvocation` `{"injectSteps": [{"systemMessage": {"systemMessage": "…"}}]}`: the
  model followed the injected text.
- `Stop` `{"decision": "continue", "reason": "…"}`: the loop went on with the reason as a message. In this build
  `continuationActive` stayed `false` on every following `Stop`; `executionNum` counted 0, 1, 2, …, and agy
  ended the loop on its own after the eleventh `Stop` (`executionNum` 10). A hook that keeps the loop going
  must read `executionNum`, not `continuationActive`.

## Not covered

`authenticate`, `session/cancel`, `session/fork`, `session/set_config_option`, a denied or cancelled
permission, MCP servers in `mcpServers`, image or audio prompts, a rate-limit or quota error.
