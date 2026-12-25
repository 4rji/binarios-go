#!/usr/bin/env python3
"""GPU agent: GET /status lists the GPUs, GET /ollama the models Ollama has loaded."""
import json
import os
import subprocess
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = 3001
OLLAMA_URL = os.environ.get('OLLAMA_URL', 'http://127.0.0.1:11434')


def read_gpus():
    # CSV sin encabezados ni unidades
    cmd = [
        'nvidia-smi',
        '--query-gpu=name,utilization.gpu,memory.used,memory.total,power.draw,power.limit',
        '--format=csv,noheader,nounits'
    ]
    result = subprocess.run(cmd, capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError(result.stderr or result.stdout)

    data = []
    for line in result.stdout.strip().split('\n'):
        name, util, mem_used, mem_total, p_draw, p_limit = [x.strip() for x in line.split(',')]
        data.append({
            'name': name,
            'utilization': f"{util}%",
            'memory': f"{mem_used}MiB / {mem_total}MiB",
            'power': f"{p_draw}W / {p_limit}W"
        })
    return data


def read_ollama():
    # Nombres de los modelos cargados en memoria ahora mismo
    with urllib.request.urlopen(f'{OLLAMA_URL}/api/ps', timeout=2) as response:
        models = json.load(response).get('models') or []
    return {'models': [m['name'] for m in models]}


ROUTES = {'/status': read_gpus, '/ollama': read_ollama}


class GPUHandler(BaseHTTPRequestHandler):
    def do_GET(self):
        read = ROUTES.get(self.path)
        if read is None:
            self.send_response(404)
            self.end_headers()
            return

        try:
            status, body = 200, json.dumps(read()).encode()
        except Exception as error:
            status, body = 500, str(error).encode()

        # Respuesta HTTP con CORS habilitado
        self.send_response(status)
        self.send_header('Content-Type', 'application/json' if status == 200 else 'text/plain')
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Access-Control-Allow-Origin', '*')
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass  # la app consulta cada pocos segundos: no llenar el journal


if __name__ == '__main__':
    server = ThreadingHTTPServer(('', PORT), GPUHandler)
    print(f"Listening on port {PORT}", flush=True)
    server.serve_forever()
