import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

LOG = "/tmp/hook.log"


class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("content-length", 0))
        body = self.rfile.read(n)
        with open(LOG, "ab") as f:
            f.write(b"--- POST " + self.path.encode() + b"\n")
            for k in ("X-Kanjia-Signature", "Content-Type", "User-Agent"):
                v = self.headers.get(k)
                if v:
                    f.write(f"{k}: {v}\n".encode())
            f.write(body + b"\n")
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"ok")

    def log_message(self, *a):
        pass


HTTPServer(("127.0.0.1", 8899), H).serve_forever()
