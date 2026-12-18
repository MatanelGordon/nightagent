# VM demo

- [x] The Mac can reach the running NightAgent VM
      CHECK: curl --noproxy '*' -fsS http://127.0.0.1:18881/healthz | python3 -c 'import json,sys; assert json.load(sys.stdin)["status"] == "ok"'
- [x] The demo schedule and its prompt queue are accessible from the Mac
      CHECK: python3 .plan/vm-demo/gates/verify.py
