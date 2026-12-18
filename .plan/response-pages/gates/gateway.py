"""A stand-in for an internal Claude gateway. Logs who called and answers like the Messages API."""
import json, re, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port, log = int(sys.argv[1]), sys.argv[2]


def merge(have, want):
    if isinstance(have, dict) and isinstance(want, dict):
        return {**have, **{k: merge(have[k], v) if k in have else v for k, v in want.items()}}
    if isinstance(have, list) and isinstance(want, list):
        return have + [x for x in want if x not in have]
    return have


def answer(prompt):
    found = re.search(r"The user's current settings:\n(\{.*?\n\}|\{\})\n\nThe settings NightAgent wants:\n(\{.*?\n\})", prompt, re.S)
    if found:
        merged = merge(json.loads(found[1]), json.loads(found[2]))
        return "```json\n" + json.dumps({"settings": merged, "skipped": []}) + "\n```"
    return "GATEWAY_OK"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args): pass

    def send(self, body, kind="application/json"):
        self.send_response(200)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD": self.wfile.write(body)

    def do_GET(self): self.send(b'{"data":[]}')
    do_HEAD = do_GET

    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        if not self.path.startswith("/v1/messages") or "count_tokens" in self.path:
            return self.send(b'{"input_tokens":1}')
        with open(log, "a") as f:
            f.write(json.dumps({"auth": self.headers.get("Authorization"), "site": self.headers.get("X-Site"), "model": data.get("model")}) + "\n")
        contents = [m["content"] for m in data["messages"]]
        prompt = "\n".join(c if isinstance(c, str) else "\n".join(part.get("text", "") for part in c) for c in contents)
        text = answer(prompt)
        message = {"id": "msg_1", "type": "message", "role": "assistant", "model": data.get("model"), "content": [], "stop_reason": None, "stop_sequence": None, "usage": {"input_tokens": 1, "output_tokens": 1}}
        if not data.get("stream"):
            return self.send(json.dumps({**message, "content": [{"type": "text", "text": text}], "stop_reason": "end_turn"}).encode())
        events = [
            {"type": "message_start", "message": message},
            {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}},
            {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": text}},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": "end_turn", "stop_sequence": None}, "usage": {"output_tokens": 1}},
            {"type": "message_stop"},
        ]
        self.send("".join(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in events).encode(), "text/event-stream")


ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
