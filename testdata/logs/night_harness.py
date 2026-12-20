"""Part of make-night.py: the session lines of Claude Code, Codex, Copilot and Pi
in the shapes of testdata/harness, and a whole session of Claude Code or Codex.
"""

from night_runs import *  # noqa: F401,F403 -- the story shares one set of helpers and its state


# ---------------------------------------------------------------- session lines


def sample(name):
    with open(os.path.join(ROOT, "testdata", "harness", name), encoding="utf-8") as f:
        return [json.loads(line) for line in f]


CLAUDE = sample("claude-tools.jsonl")
CLAUDE_LIMIT = sample("claude-limit.jsonl")
COPILOT = sample("copilot-tools.jsonl")
PI = sample("pi-tools.jsonl")


def iso(t):
    return stamp(t)


def spread(t0, t1, actions):
    """Runs each action at an even step between t0 and t1."""
    n = len(actions)
    for i, action in enumerate(actions):
        action(t0 + (t1 - t0) * (i / max(n - 1, 1)))


def attempt_line(r, p, t, resuming):
    """The first line of an attempt names the moment it was launched, written once its worktree is ready."""
    launched = [e["at"] for e in p.events if e["status"] == "running"][-1]
    assert launched <= t
    steplog(r, p, t, "[NightAgent] attempt at %s (resuming: %s)" % (launched.astimezone(LOCAL).strftime("%Y-%m-%dT%H:%M:%S+02:00"), "true" if resuming else "false"))


class Claude:
    model = "claude-sonnet-4-6"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.n = r, p, cwd, 0

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line) if not isinstance(line, str) else line)

    def init(self, t, sid):
        line = json.loads(json.dumps(CLAUDE[0]))
        dashed = self.cwd.replace("/", "-")
        line.update({"cwd": self.cwd, "session_id": sid, "model": self.model, "uuid": uid(sid, t, "init"),
                     "memory_paths": {"auto": HOME + "/.claude/projects/" + dashed + "/memory/"}, "original_cwd": self.cwd,
                     "messaging_socket_path": "/tmp/cc-socks/%d.sock" % (4000 + int(sha(sid, t, n=4), 16) % 5000),
                     "written_at": iso(t)})
        self.put(t, line)

    def text(self, t, sid, text):
        line = json.loads(json.dumps(CLAUDE[4]))
        line["message"].update({"id": "msg_" + sha(sid, t, n=24), "model": self.model, "content": [{"type": "text", "text": text}],
                                "usage": {"input_tokens": 3, "output_tokens": 180}})
        line.update({"session_id": sid, "uuid": uid(sid, t, "text"), "timestamp": iso(t)})
        self.put(t, line)

    def tool(self, t, sid, name, tool_input, result, is_error=False, gap=2.0):
        self.n += 1
        call = "toolu_" + sha(sid, self.n, t, n=24)
        use = json.loads(json.dumps(CLAUDE[1]))
        use["message"].update({"id": "msg_" + sha(sid, t, "use", n=24), "model": self.model,
                               "content": [{"type": "tool_use", "id": call, "name": name, "input": tool_input}],
                               "usage": {"input_tokens": 3, "output_tokens": 95}})
        use.update({"session_id": sid, "uuid": uid(sid, t, "use"), "timestamp": iso(t)})
        self.put(t, use)
        done = t + timedelta(seconds=gap)
        answer = json.loads(json.dumps(CLAUDE[9] if is_error else CLAUDE[3]))
        part = {"tool_use_id": call, "type": "tool_result", "content": result, "is_error": is_error}
        answer["message"]["content"] = [part]
        answer.update({"session_id": sid, "uuid": uid(sid, t, "result"), "timestamp": iso(done)})
        if is_error:
            answer["tool_use_result"] = "Error: " + result
        elif name == "Bash":
            answer["tool_use_result"] = {"stdout": result, "stderr": "", "interrupted": False, "isImage": False, "noOutputExpected": False}
        elif name == "Read":
            answer["tool_use_result"] = {"type": "text", "file": {"filePath": tool_input["file_path"], "numLines": result.count("\n") + 1, "startLine": 1, "totalLines": result.count("\n") + 1}}
        else:
            answer["tool_use_result"] = {"filePath": tool_input["file_path"], "type": "update" if name == "Edit" else "create"}
        answer["tool_result_meta"] = [{"id": call, "permission_decision": {"decision": "accept", "source": "config", "reason_type": "mode"}}]
        self.put(done, answer)

    def result(self, t, sid, text, turns, cost, seconds):
        line = json.loads(json.dumps(CLAUDE[5]))
        line.update({"session_id": sid, "result": text, "num_turns": turns, "total_cost_usd": cost, "duration_ms": int(seconds * 1000),
                     "duration_api_ms": int(seconds * 700), "uuid": uid(sid, t, "end"), "written_at": iso(t),
                     "modelUsage": {}, "model_usage_since_last_result": {}})
        line["usage"].update({"input_tokens": 41 * turns, "output_tokens": 310 * turns, "cache_read_input_tokens": 9200 * turns})
        self.put(t, line)

    def max_turns(self, t, sid, turns, cost, seconds):
        self.put(t, {"type": "result", "subtype": "error_max_turns", "duration_ms": int(seconds * 1000), "duration_api_ms": int(seconds * 650),
                     "is_error": True, "num_turns": turns, "stop_reason": "tool_use", "session_id": sid, "total_cost_usd": cost,
                     "usage": {"input_tokens": 37 * turns, "cache_read_input_tokens": 8800 * turns, "output_tokens": 240 * turns},
                     "permission_denials": [], "errors": [], "uuid": uid(sid, t, "max")})

    def limit(self, t, sid, resets):
        init = dict(CLAUDE_LIMIT[0], cwd=self.cwd, session_id=sid, model=self.model)
        self.put(t, init)
        end = json.loads(json.dumps(CLAUDE_LIMIT[1]))
        end.update({"session_id": sid, "result": "You've hit your 5-hour limit · resets %s (Asia/Jerusalem)" % resets, "duration_ms": 512})
        self.put(t + timedelta(milliseconds=512), end)


class Codex:
    def __init__(self, r, p):
        self.r, self.p, self.item = r, p, 0

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, thread):
        self.item = 0
        self.put(t, {"type": "thread.started", "thread_id": thread})
        self.put(t + timedelta(milliseconds=40), {"type": "turn.started"})

    def next_id(self):
        self.item += 1
        return "item_%d" % (self.item - 1)

    def reasoning(self, t, text):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "reasoning", "text": text}})

    def command(self, t, command, output, code=0, gap=3.0):
        item = self.next_id()
        line = "/bin/bash -lc %s" % ("'" + command + "'")
        self.put(t, {"type": "item.started", "item": {"id": item, "type": "command_execution", "command": line, "aggregated_output": "", "exit_code": None, "status": "in_progress"}})
        self.put(t + timedelta(seconds=gap), {"type": "item.completed", "item": {"id": item, "type": "command_execution", "command": line, "aggregated_output": output,
                                                                                  "exit_code": code, "status": "completed" if code == 0 else "failed"}})

    def change(self, t, paths):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "file_change", "changes": [{"path": p, "kind": k} for p, k in paths], "status": "completed"}})

    def say(self, t, text):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "agent_message", "text": text}})

    def end(self, t, prompt, cached, output):
        self.put(t, {"type": "turn.completed", "usage": {"input_tokens": prompt, "cached_input_tokens": cached, "cache_write_input_tokens": 0, "output_tokens": output, "reasoning_output_tokens": output // 3}})


class Copilot:
    model = "gpt-5.2"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.last, self.turn = r, p, cwd, None, 0

    def put(self, t, kind, data, ephemeral=False):
        line = {"type": kind, "data": data}
        if ephemeral:
            line["ephemeral"] = True
        ident = uid(self.p.name, kind, t)
        line.update({"id": ident, "timestamp": iso(t), "parentId": self.last})
        self.last = ident
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, sid, prompt, resume=False):
        if resume:
            self.put(t, "session.resume", {"sessionId": sid, "resumeTime": iso(t), "eventCount": 41, "selectedModel": self.model, "context": {"cwd": self.cwd}})
        else:
            data = json.loads(json.dumps(COPILOT[0]["data"]))
            data.update({"sessionId": sid, "startTime": iso(t), "selectedModel": self.model, "context": {"cwd": self.cwd}})
            self.put(t, "session.start", data)
        self.put(t + timedelta(milliseconds=60), "user.message", {"content": prompt, "messageId": uid(sid, t, "user"), "hasSubmittedTask": True, "delivery": "idle", "turnId": str(self.turn)})

    def bash(self, t, sid, command, output, code=0, gap=4.0):
        call = "call_" + sha(sid, t, command, n=24)
        self.put(t, "assistant.turn_start", {"turnId": str(self.turn), "agentMode": "interactive"})
        self.put(t + timedelta(milliseconds=900), "assistant.message", {"messageId": uid(sid, t, "msg"), "model": self.model, "content": "",
                 "toolRequests": [{"toolCallId": call, "name": "bash", "arguments": {"command": command, "description": command.split()[0]}, "type": "function", "toolTitle": "Running command"}],
                 "outputTokens": 64, "turnId": str(self.turn)})
        self.put(t + timedelta(milliseconds=950), "tool.execution_start", {"toolCallId": call, "toolName": "bash", "toolTitle": "Running command", "arguments": {"command": command, "description": command.split()[0]}, "model": self.model, "turnId": str(self.turn)})
        content = output + "\n<shellId: 0 completed with exit code %d>" % code
        done = t + timedelta(seconds=gap)
        self.put(done, "tool.execution_complete", {"toolCallId": call, "success": True, "model": self.model, "result": {"content": content, "detailedContent": content, "structuredContent": {"shellId": "0"}},
                 "turnId": str(self.turn), "shellExecution": {"exitCode": code}})
        self.put(done + timedelta(milliseconds=30), "assistant.turn_end", {"turnId": str(self.turn)})
        self.turn += 1

    def say(self, t, sid, text):
        self.put(t, "assistant.turn_start", {"turnId": str(self.turn), "agentMode": "interactive"})
        self.put(t + timedelta(seconds=2), "assistant.message", {"messageId": uid(sid, t, "say"), "model": self.model, "content": text, "toolRequests": [], "outputTokens": 410, "turnId": str(self.turn)})
        self.put(t + timedelta(seconds=2, milliseconds=40), "assistant.turn_end", {"turnId": str(self.turn)})
        self.turn += 1

    def end(self, t, sid, seconds, added, removed, files):
        steplog(self.r, self.p, t, enc({"type": "result", "timestamp": iso(t), "sessionId": sid, "exitCode": 0,
                                        "usage": {"premiumRequests": 1, "totalApiDurationMs": int(seconds * 600), "sessionDurationMs": int(seconds * 1000),
                                                  "codeChanges": {"linesAdded": added, "linesRemoved": removed, "filesModified": files}}}))


class Pi:
    model = "qwen3-coder-30b"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.messages = r, p, cwd, []

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, sid, prompt):
        self.put(t, {"type": "session", "version": 3, "id": sid, "timestamp": iso(t), "cwd": self.cwd})
        self.put(t, {"type": "agent_start"})
        self.put(t, {"type": "turn_start"})
        system = {"role": "system", "content": "", "sections": {"preamble": PI[3]["message"]["sections"]["preamble"]}, "timestamp": ms(t)}
        user = {"role": "user", "content": [{"type": "text", "text": prompt}], "timestamp": ms(t)}
        self.put(t + timedelta(milliseconds=5), {"type": "message_end", "message": system})
        self.put(t + timedelta(milliseconds=6), {"type": "message_end", "message": user})
        self.messages = [user]

    def assistant(self, content, t, stop):
        return {"role": "assistant", "content": content, "api": "openai-completions", "provider": "vllm", "model": self.model,
                "usage": {"input": 5200, "output": 140, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 5340}, "stopReason": stop,
                "timestamp": ms(t), "responseId": "chatcmpl-" + sha(self.p.name, t, n=16), "durationMs": 2300}

    def tool(self, t, name, arguments, output, is_error=False, gap=2.0):
        call = "call_" + sha(self.p.name, t, n=20)
        message = self.assistant([{"type": "toolCall", "id": call, "name": name, "arguments": arguments}], t, "toolUse")
        self.put(t, {"type": "message_end", "message": message})
        self.put(t + timedelta(milliseconds=20), {"type": "tool_execution_start", "toolCallId": call, "toolName": name, "args": arguments})
        done = t + timedelta(seconds=gap)
        text = output + ("\n\n\nCommand exited with code 1" if is_error else "")
        self.put(done, {"type": "tool_execution_end", "toolCallId": call, "toolName": name, "result": {"content": [{"type": "text", "text": text}]}, "isError": is_error, "durationMs": int(gap * 1000)})
        result = {"role": "toolResult", "toolCallId": call, "toolName": name, "content": [{"type": "text", "text": text}], "isError": is_error, "durationMs": int(gap * 1000), "timestamp": ms(done)}
        self.put(done + timedelta(milliseconds=3), {"type": "message_end", "message": result})
        self.messages += [message, result]

    def say(self, t, text):
        message = self.assistant([{"type": "text", "text": text}], t, "stop")
        self.put(t, {"type": "message_end", "message": message})
        self.messages.append(message)

    def end(self, t):
        self.put(t, {"type": "agent_end", "messages": self.messages})
        self.put(t + timedelta(milliseconds=4), {"type": "agent_settled", "aborted": False})


NOTE = ("You are running unattended overnight. Do not ask questions. Commit your work to the current branch. "
        "End with a ## Summary section covering what you did, why, and anything left undone or uncertain.")


def claude_work(c, sid, t0, t1, tools, summary, turns, cost):
    """A Claude Code session that runs the tools and ends with its summary."""
    actions = [lambda t: c.init(t, sid)]
    for tool in tools:
        if isinstance(tool, str):
            actions.append(lambda t, text=tool: c.text(t, sid, text))
        else:
            actions.append(lambda t, tool=tool: c.tool(t, sid, *tool))
    actions.append(lambda t: c.text(t, sid, summary))
    spread(t0, t1 - timedelta(seconds=3), actions)
    c.result(t1, sid, summary, turns, cost, (t1 - t0).total_seconds())


def codex_work(x, thread, t0, t1, items, summary, usage):
    x.start(t0, thread)
    actions = []
    for item in items:
        kind = item[0]
        if kind == "think":
            actions.append(lambda t, item=item: x.reasoning(t, item[1]))
        elif kind == "run":
            actions.append(lambda t, item=item: x.command(t, *item[1:]))
        else:
            actions.append(lambda t, item=item: x.change(t, item[1]))
    spread(t0 + timedelta(seconds=4), t1 - timedelta(seconds=8), actions)
    x.say(t1 - timedelta(seconds=2), summary)
    x.end(t1, *usage)
