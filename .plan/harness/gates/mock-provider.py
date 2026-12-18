#!/usr/bin/env python3
"""Loopback stand-in for the model APIs that coding harnesses call.

Serves Anthropic Messages, OpenAI Chat Completions and OpenAI Responses, so the
real Claude Code, Codex, Copilot and Pi CLIs can run with no account and no
network. Every answer names the model and how many task prompts the request held,
which lets a check prove that a resumed session kept its history. A prompt that
holds [RUN: command] first gets a call to the harness's own shell tool, so a check
can see whether the harness was allowed to run it.

Usage: mock-provider.py PORT LOG_FILE
While LOG_FILE.limit exists, every model request is refused with the HTTP status
written in it, or 429.
"""
import json
import os
import re
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT, LOG = int(sys.argv[1]), sys.argv[2]
# It names no limit on purpose, so a check passes only on what a CLI itself reports.
REFUSAL = "Mock provider refused the request"


def subscription_limit():
    """The headers Anthropic sends when a Claude subscription runs out."""
    reset = str(int(time.time()) + 3600)
    return {"anthropic-ratelimit-unified-" + name: value for name, value in (
        ("status", "rejected"), ("reset", reset), ("representative-claim", "five_hour"),
        ("5h-status", "rejected"), ("5h-reset", reset))}


def user_text(message):
    content = message.get("content", "")
    if isinstance(content, str):
        return content
    return " ".join(part.get("text", "") for part in content if isinstance(part, dict))


def user_turns(body):
    messages = body.get("messages") or body.get("input") or []
    if isinstance(messages, str):
        return [messages]
    return [user_text(m) for m in messages if isinstance(m, dict) and m.get("role") == "user"]


def shell_call(body, command):
    """Returns the name and arguments of the shell tool this harness offers."""
    for tool in body.get("tools") or []:
        tool = tool.get("function", tool)
        if tool.get("name") in ("Bash", "bash", "exec_command"):
            key = "cmd" if tool["name"] == "exec_command" else "command"
            return tool["name"], {key: command, **({} if key == "cmd" else {"description": "Run the mock task"})}
    return None


def has_tool_result(body):
    items = [m for m in body.get("messages") or body.get("input") or [] if isinstance(m, dict)]
    parts = [p for m in items if isinstance(m.get("content"), list) for p in m["content"] if isinstance(p, dict)]
    return any(m.get("role") == "tool" or m.get("type") == "function_call_output" for m in items) or \
        any(p.get("type") == "tool_result" for p in parts)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def reply(self, status, payload, kind="application/json", headers=None):
        data = payload if isinstance(payload, bytes) else json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(data)

    def events(self, items):
        lines = []
        for item in items:
            if "type" in item:
                lines.append("event: " + item["type"])
            lines.append("data: " + json.dumps(item) + "\n")
        self.reply(200, ("\n".join(lines) + "\n").encode(), "text/event-stream")

    def do_HEAD(self):
        self.reply(200, b"")

    def do_GET(self):
        self.reply(200, {"object": "list", "data": [{"id": "mock-model", "object": "model"}], "models": []})

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        try:
            body = json.loads(raw or b"{}")
        except ValueError:
            body = {}
        path = self.path.split("?")[0]
        if path.endswith("/count_tokens"):
            return self.reply(200, {"input_tokens": 10})
        if not path.endswith(("/messages", "/chat/completions", "/responses")):
            return self.reply(200, {})
        turns = user_turns(body)
        limited = os.path.exists(LOG + ".limit")
        with open(LOG, "a") as log:
            log.write(json.dumps({"path": path, "model": body.get("model"), "limited": limited, "turns": turns}) + "\n")
        if limited:
            with open(LOG + ".limit") as limit:
                status = int(limit.read().strip() or 429)
            code = "quota_exceeded" if status == 402 else "rate_limit_exceeded"
            error = {"type": "rate_limit_error", "code": code, "message": REFUSAL}
            headers = subscription_limit() if path.endswith("/messages") else None
            return self.reply(status, {"type": "error", "error": error}, headers=headers)
        # Claude Code joins a refused prompt and the next one into a single message.
        seen = "\n".join(turns)
        prompts = sum(seen.count(mark) for mark in ("[MOCK-TASK]", "Continue where you left off"))
        text = "## Summary\n\nMock answer from %s with %d task turns." % (body.get("model"), prompts)
        task = re.search(r"\[RUN: (.*?)\]", seen)
        call = shell_call(body, task.group(1)) if task and not has_tool_result(body) else None
        if path.endswith("/messages"):
            return self.anthropic_tool(body, *call) if call else self.anthropic_messages(body, text)
        if path.endswith("/responses"):
            return self.responses_tool(body, *call) if call else self.openai_responses(body, text)
        return self.chat_tool(body, *call) if call else self.openai_chat(body, text)

    def anthropic_tool(self, body, name, arguments):
        message = {"id": "msg_tool", "type": "message", "role": "assistant", "model": body.get("model"),
                   "content": [], "stop_reason": None, "stop_sequence": None,
                   "usage": {"input_tokens": 10, "output_tokens": 1}}
        self.events([
            {"type": "message_start", "message": message},
            {"type": "content_block_start", "index": 0,
             "content_block": {"type": "tool_use", "id": "toolu_mock", "name": name, "input": {}}},
            {"type": "content_block_delta", "index": 0,
             "delta": {"type": "input_json_delta", "partial_json": json.dumps(arguments)}},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": "tool_use", "stop_sequence": None},
             "usage": {"output_tokens": 9}},
            {"type": "message_stop"},
        ])

    def responses_tool(self, body, name, arguments):
        item = {"type": "function_call", "id": "fc_mock", "call_id": "call_mock", "name": name,
                "arguments": json.dumps(arguments), "status": "completed"}
        done = {"id": "resp_tool", "object": "response", "model": body.get("model"), "status": "completed",
                "output": [item], "usage": {"input_tokens": 10, "output_tokens": 9, "total_tokens": 19}}
        self.events([
            {"type": "response.created", "response": {**done, "status": "in_progress", "output": []}},
            {"type": "response.output_item.done", "output_index": 0, "item": item},
            {"type": "response.completed", "response": done},
        ])

    def chat_tool(self, body, name, arguments):
        base = {"id": "chat_tool", "created": 1, "model": body.get("model")}
        call = {"index": 0, "id": "call_mock", "type": "function",
                "function": {"name": name, "arguments": json.dumps(arguments)}}
        if not body.get("stream"):
            message = {"role": "assistant", "content": None, "tool_calls": [call]}
            return self.reply(200, {**base, "object": "chat.completion", "choices": [
                {"index": 0, "message": message, "finish_reason": "tool_calls"}],
                "usage": {"prompt_tokens": 10, "completion_tokens": 9, "total_tokens": 19}})
        chunk = {**base, "object": "chat.completion.chunk"}
        steps = [{**chunk, "choices": [{"index": 0, "delta": {"role": "assistant", "tool_calls": [call]}, "finish_reason": None}]},
                 {**chunk, "choices": [{"index": 0, "delta": {}, "finish_reason": "tool_calls"}]}]
        data = "".join("data: " + json.dumps(step) + "\n\n" for step in steps) + "data: [DONE]\n\n"
        self.reply(200, data.encode(), "text/event-stream")

    def anthropic_messages(self, body, text):
        message = {"id": "msg_mock", "type": "message", "role": "assistant", "model": body.get("model"),
                   "content": [], "stop_reason": None, "stop_sequence": None,
                   "usage": {"input_tokens": 10, "output_tokens": 1}}
        if not body.get("stream"):
            return self.reply(200, {**message, "content": [{"type": "text", "text": text}], "stop_reason": "end_turn"})
        self.events([
            {"type": "message_start", "message": message},
            {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}},
            {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": text}},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": "end_turn", "stop_sequence": None},
             "usage": {"output_tokens": 9}},
            {"type": "message_stop"},
        ])

    def openai_responses(self, body, text):
        part = {"type": "output_text", "text": text, "annotations": []}
        item = {"type": "message", "id": "item_mock", "role": "assistant", "status": "completed", "content": [part]}
        usage = {"input_tokens": 10, "input_tokens_details": {"cached_tokens": 0}, "output_tokens": 9,
                 "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": 19}
        done = {"id": "resp_mock", "object": "response", "model": body.get("model"), "status": "completed",
                "output": [item], "usage": usage}
        if not body.get("stream"):
            return self.reply(200, done)
        where = {"item_id": "item_mock", "output_index": 0, "content_index": 0}
        self.events([
            {"type": "response.created", "response": {**done, "status": "in_progress", "output": []}},
            {"type": "response.output_item.added", "output_index": 0,
             "item": {**item, "status": "in_progress", "content": []}},
            {"type": "response.content_part.added", **where, "part": {**part, "text": ""}},
            {"type": "response.output_text.delta", **where, "delta": text},
            {"type": "response.output_text.done", **where, "text": text},
            {"type": "response.content_part.done", **where, "part": part},
            {"type": "response.output_item.done", "output_index": 0, "item": item},
            {"type": "response.completed", "response": done},
        ])

    def openai_chat(self, body, text):
        base = {"id": "chat_mock", "created": 1, "model": body.get("model")}
        usage = {"prompt_tokens": 10, "completion_tokens": 9, "total_tokens": 19}
        if not body.get("stream"):
            choice = {"index": 0, "message": {"role": "assistant", "content": text}, "finish_reason": "stop"}
            return self.reply(200, {**base, "object": "chat.completion", "choices": [choice], "usage": usage})
        chunk = {**base, "object": "chat.completion.chunk"}
        steps = [
            {**chunk, "choices": [{"index": 0, "delta": {"role": "assistant", "content": text}, "finish_reason": None}]},
            {**chunk, "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]},
            {**chunk, "choices": [], "usage": usage},
        ]
        data = "".join("data: " + json.dumps(step) + "\n\n" for step in steps) + "data: [DONE]\n\n"
        self.reply(200, data.encode(), "text/event-stream")


ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
