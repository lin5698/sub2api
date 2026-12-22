"""Offline CLI contract tests. Requires ffmpeg and ffprobe on PATH."""

import base64
import http.client
import http.server
import io
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import threading
import unittest
import wave


SCRIPT = Path(__file__).resolve().parents[2] / 'frontend/public/examples/local_video.py'
QUESTION = 'What happens after the sound?'
ANSWER = {'type': 'message', 'content': [{'type': 'output_text', 'text': 'A triangle.'}]}
CALL = {'type': 'function_call', 'name': 'read_local_frames', 'call_id': 'call_1',
        'arguments': '{"start_seconds":2.11,"end_seconds":4.2}'}


def completed(*items):
    return {'status': 'completed', 'output': items}


class Handler(http.server.BaseHTTPRequestHandler):
    def respond(self):
        data = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        self.server.requests.append((self.command, self.path, self.headers, json.loads(data or b'{}')))
        status, reply = self.server.replies.pop(0) if self.server.replies else (500, {})
        self.send_response(status)
        if status in (302, 307):
            self.send_header('Location', '/redirected')
        self.end_headers()
        self.wfile.write(json.dumps(reply).encode())

    do_POST = do_GET = respond

    def log_message(self, *args):
        pass


class LocalVideoTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.directory = Path(tmp.name)
        cls.video = cls.directory / 'private video $.mp4'
        cls.long = cls.directory / 'long.mp4'
        cls.delayed = cls.directory / 'delayed.mp4'
        for path, video, audio in [
            (cls.video, 'testsrc2=s=128x72:r=4:d=6', r'sine=frequency=440:duration=6,volume=0:enable=lt(t\,1)'),
            (cls.long, 'color=s=32x32:r=1:d=602', 'anullsrc=r=8000:cl=mono:d=602'),
        ]:
            subprocess.run(['ffmpeg', '-nostdin', '-v', 'error', '-f', 'lavfi', '-i', video,
                            '-f', 'lavfi', '-i', audio, '-c:v', 'mpeg4', '-c:a', 'aac', str(path)],
                           check=True, env={'PATH': os.environ['PATH']})
        subprocess.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(cls.video), '-itsoffset', '2',
                        '-f', 'lavfi', '-i', 'sine=frequency=440:duration=4', '-map', '0:v', '-map', '1:a',
                        '-c:v', 'copy', '-c:a', 'aac', str(cls.delayed)],
                       check=True, env={'PATH': os.environ['PATH']})
        cls.server = http.server.HTTPServer(('127.0.0.1', 0), Handler)
        cls.addClassCleanup(cls.server.server_close)
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.addClassCleanup(cls.server.shutdown)
        cls.base = f'http://127.0.0.1:{cls.server.server_port}/v1'

    def run_cli(self, *options, mode='local_av', video=None, replies=(), ok=True, key='test-only',
                api_path='/v1/responses'):
        self.server.requests = []
        self.server.replies = list(replies)
        result = subprocess.run([
            sys.executable, '-B', str(SCRIPT), str(video or self.video), '--base-url', self.base,
            '--model', 'gpt-6.3-astra', '--mode', mode, '--question', QUESTION, *options,
        ], env={'PATH': os.environ['PATH'], 'SUB2API_API_KEY': key},
           capture_output=True, text=True, timeout=90)
        self.assertEqual(result.returncode == 0, ok, result.stderr)
        self.assertNotIn('Traceback', result.stderr)
        for private in ('test-only', 'private-error', self.video.name):
            self.assertNotIn(private, result.stdout + result.stderr)
        self.assertEqual(result.stdout.strip(), 'A triangle.' if ok else '')
        bodies = []
        for method, path, headers, body in self.server.requests:
            self.assertEqual((method, path), ('POST', api_path))
            self.assertEqual(headers.get('Authorization'), 'Bearer test-only')
            self.assertEqual(headers.get_content_type(), 'application/json')
            self.assertEqual(body['model'], 'gpt-6.3-astra')
            self.assertEqual(body['metadata'], {'sub2api_media_mode': mode})
            self.assertIs(body['store'], False)
            self.assertIs(body['stream'], False)
            self.assertNotIn('previous_response_id', body)
            self.assertNotIn(self.video.name, json.dumps(body))
            self.assertNotIn('test-only', json.dumps(body))
            bodies.append(body)
        return bodies

    def check_audio(self, message, duration):
        self.assertEqual(message['role'], 'user')
        self.assertIn(QUESTION, json.dumps(message))
        audio, = [part['audio_url'] for part in message['content'] if part['type'] == 'input_audio']
        prefix, data = audio.split(',')
        self.assertEqual(prefix, 'data:audio/wav;base64')
        with wave.open(io.BytesIO(base64.b64decode(data, validate=True))) as wav:
            self.assertEqual((wav.getframerate(), wav.getnchannels(), wav.getsampwidth()), (16000, 1, 2))
            self.assertAlmostEqual(wav.getnframes() / 16000, duration, places=2)
            self.assertTrue(any(wav.readframes(4000)))  # The first second of the original is silent.

    def check_frames(self, message, start, end, rate=4):
        self.assertEqual(message['role'], 'user')
        times = []
        for i, part in enumerate(message['content']):
            if part['type'] != 'input_image':
                continue
            label = message['content'][i - 1]
            self.assertEqual(label['type'], 'input_text')
            self.assertRegex(label['text'], r'^Frame at [0-9.]+ s$')
            stamp = float(label['text'].split()[2])
            self.assertTrue(start <= stamp < end)
            # Our synthetic source has frames at exact multiples of 1/rate.
            self.assertAlmostEqual(stamp * rate, round(stamp * rate), places=5)
            times.append(stamp)
            prefix, data = part['image_url'].split(',')
            self.assertEqual(prefix, 'data:image/jpeg;base64')
            jpg = base64.b64decode(data, validate=True)
            self.assertTrue(jpg.startswith(b'\xff\xd8') and jpg.endswith(b'\xff\xd9'))
        self.assertEqual(times, sorted(set(times)))
        self.assertTrue(1 <= len(times) <= 24)
        return times

    def test_av_real_source_timestamps(self):
        request, = self.run_cli('--start', '1.1', '--end', '4.2', replies=[(200, completed(ANSWER))])
        self.assertNotIn('tools', request)
        message, = request['input']
        self.check_audio(message, 3.1)
        times = self.check_frames(message, 1.1, 4.2)
        self.assertGreaterEqual(len(times), 2)
        self.assertEqual(times[0], 1.25)
        # Decode source frame five independently of the example's seek and timestamp logic.
        expected = subprocess.check_output([
            'ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.video), '-vf', r'select=eq(n\,5)',
            '-frames:v', '1', '-q:v', '3', '-c:v', 'mjpeg', '-f', 'image2pipe', 'pipe:1',
        ], env={'PATH': os.environ['PATH']})
        image = next(p['image_url'] for p in message['content'] if p['type'] == 'input_image')
        self.assertEqual(base64.b64decode(image.split(',')[1]), expected)

    def test_seek_replays_only_required_fields(self):
        first, second = self.run_cli('--start', '1.1', '--end', '4.8', mode='local_seek', replies=[
            (200, completed({'type': 'reasoning', 'id': 'omit'}, dict(CALL, status='completed', id='omit'))),
            (200, completed(ANSWER)),
        ])
        original, = first['input']
        self.check_audio(original, 3.7)
        self.assertNotIn('input_image', json.dumps(original))
        self.assertIn('1.1', json.dumps(original))
        self.assertIn('4.8', json.dumps(original))
        self.assertIn('30', ' '.join(p['text'] for p in original['content'] if p['type'] == 'input_text'))
        tool, = first['tools']
        self.assertEqual((tool['type'], tool['name']), ('function', 'read_local_frames'))
        params = tool['parameters']
        self.assertEqual(set(params['required']), {'start_seconds', 'end_seconds'})
        self.assertEqual(set(params['properties']), set(params['required']))
        self.assertIs(params['additionalProperties'], False)
        self.assertEqual(first['tool_choice'], 'required')
        self.assertIs(first['parallel_tool_calls'], False)
        self.assertEqual(first['tools'], second['tools'])
        self.assertEqual(second['tool_choice'], 'none')
        replay, call, receipt, frames = second['input']
        self.assertEqual(replay, original)
        self.assertEqual(call, CALL)
        self.assertEqual(receipt['type'], 'function_call_output')
        self.assertEqual(receipt['call_id'], CALL['call_id'])
        self.assertIsInstance(receipt['output'], str)
        self.assertNotIn('input_audio', json.dumps(frames))
        times = self.check_frames(frames, 2.11, 4.2)
        self.assertEqual(len(times), 5)  # 2.09 seconds at two samples per second.

    def test_seek_budget_and_original_time_bounds(self):
        for stop in (591, 591.01):
            call = dict(CALL, arguments=json.dumps({'start_seconds': 561, 'end_seconds': stop}))
            good = stop == 591
            requests = self.run_cli('--start', '561', '--end', '602', video=self.long, mode='local_seek',
                                    replies=[(200, completed(call)), (200, completed(ANSWER))], ok=good)
            self.assertEqual(len(requests), 2 if good else 1)
            if good:
                times = self.check_frames(requests[-1]['input'][-1], 561, 591, rate=1)
                self.assertEqual(len(times), 8)

    def test_delayed_audio_stays_in_sync(self):
        request, = self.run_cli('--start', '1.1', '--end', '4.2', video=self.delayed,
                                 replies=[(200, completed(ANSWER))])
        data, = [part['audio_url'] for part in request['input'][0]['content'] if part['type'] == 'input_audio']
        with wave.open(io.BytesIO(base64.b64decode(data.split(',')[1]))) as wav:
            self.assertEqual(wav.getnframes(), 49600)
            self.assertFalse(any(wav.readframes(12800)))  # 0.8 s of the original delay remains.
            wav.setpos(16000)
            self.assertTrue(any(wav.readframes(1600)))
        self.assertEqual(len(self.run_cli('--start', '0', '--end', '1', video=self.delayed, ok=False)), 0)

    def test_audio_ending_early_keeps_the_selected_length(self):
        short = self.directory / 'short-track.mp4'
        subprocess.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.video), '-f', 'lavfi', '-i',
                        'sine=frequency=440:duration=2', '-map', '0:v', '-map', '1:a', '-c:v', 'copy',
                        '-c:a', 'aac', str(short)], check=True, env={'PATH': os.environ['PATH']})
        request, = self.run_cli('--start', '1.1', '--end', '4.2', video=short, replies=[(200, completed(ANSWER))])
        data, = [part['audio_url'] for part in request['input'][0]['content'] if part['type'] == 'input_audio']
        with wave.open(io.BytesIO(base64.b64decode(data.split(',')[1]))) as wav:
            self.assertEqual(wav.getnframes(), 49600)
            self.assertTrue(any(wav.readframes(8000)))
            wav.setpos(16000)
            self.assertFalse(any(wav.readframes(33600)))
        self.assertEqual(self.run_cli('--start', '3', '--end', '4', video=short, ok=False), [])

    def test_short_selection_and_nonfinite_boundaries(self):
        for start, end in [('0', '0.0999'), ('0', 'inf'), ('nan', '2'), ('0', 'nan')]:
            with self.subTest(start=start, end=end):
                self.assertEqual(self.run_cli('--start', start, '--end', end, ok=False), [])
        request, = self.run_cli('--start', '2', '--end', '2.1', replies=[(200, completed(ANSWER))])
        self.assertEqual(self.check_frames(request['input'][0], 2, 2.1), [2])

    def test_bad_tool_calls_stop_before_second_request(self):
        invalid = [completed(), completed(CALL, CALL), completed(CALL, {'type': 'custom_tool_call'}),
                   dict(completed(CALL), status='incomplete'), completed(dict(CALL, status='in_progress')),
                   completed(dict(CALL, name='other')), completed(dict(CALL, call_id=' ')),
                   completed(dict(CALL, arguments=42)), completed(dict(CALL, call_id='a b')),
                   completed(dict(CALL, call_id='a\x00b')), dict(completed(CALL), error={}),
                   completed(dict(CALL, arguments=' ' * 1024 + CALL['arguments']))]
        for args in ('{', '[]', '{"start_seconds":2}', '{"start_seconds":1,"end_seconds":2}',
                     '{"start_seconds":2,"end_seconds":5}', '{"start_seconds":3,"end_seconds":2}',
                     '{"start_seconds":2,"end_seconds":2}', '{"start_seconds":true,"end_seconds":3}',
                     '{"start_seconds":"2","end_seconds":3}', '{"start_seconds":NaN,"end_seconds":3}',
                     '{"start_seconds":2,"end_seconds":Infinity}', '{"start_seconds":2,"end_seconds":1e999}',
                     '{"start_seconds":2,"start_seconds":3,"end_seconds":4}',
                     '{"start_seconds":2,"end_seconds":3,"path":"private-error"}'):
            invalid.append(completed(dict(CALL, arguments=args)))
        for reply in invalid:
            with self.subTest(reply=reply):
                bodies = self.run_cli('--start', '1.1', '--end', '4.8', mode='local_seek',
                                      replies=[(200, reply)], ok=False)
                self.assertEqual(len(bodies), 1)

    def test_no_retry_redirect_or_error_echo(self):
        for status in (302, 307, 400, 503, 200):
            with self.subTest(status=status):
                bodies = self.run_cli(replies=[(status, {'error': {'message': 'private-error'}})], ok=False)
                self.assertEqual(len(bodies), 1)
        for bad in (completed(CALL, ANSWER), dict(completed(ANSWER), status='incomplete'),
                    completed(dict(ANSWER, status='incomplete')), completed()):
            bodies = self.run_cli(mode='local_seek', replies=[(200, completed(CALL)), (200, bad)], ok=False)
            self.assertEqual(len(bodies), 2)

    def test_endpoint_rules_without_making_connections(self):
        endpoint = runpy.run_path(str(SCRIPT))['endpoint']
        connection, path = endpoint('https://example.invalid/site/prefix/v1/')
        self.assertIsInstance(connection, http.client.HTTPSConnection)
        self.assertEqual(connection.host, 'example.invalid')
        self.assertEqual(path, '/site/prefix/v1/responses')
        self.assertIsInstance(endpoint('http://[::1]:8080/v1')[0], http.client.HTTPConnection)
        for url in ('http://example.invalid/v1', 'https://user@example.invalid/v1',
                    'https://example.invalid/v1?query=1', 'https://example.invalid/other',
                    'http://localhost.example.invalid/v1', 'file:///v1'):
            with self.subTest(url=url), self.assertRaises(SystemExit):
                endpoint(url)

    def test_gateway_path_prefix(self):
        base = self.base.removesuffix('/v1') + '/site/prefix/v1/'
        bodies = self.run_cli('--base-url', base, api_path='/site/prefix/v1/responses', mode='local_seek',
                              replies=[(200, completed(CALL)), (200, completed(ANSWER))])
        self.assertEqual(len(bodies), 2)

    def test_local_input_and_range_limits(self):
        playlist = self.directory / 'playlist.mp4'
        playlist.write_text('#EXTM3U\n' + self.base + '/external\n')
        silent = self.directory / 'no-audio.mp4'
        subprocess.run(['ffmpeg', '-v', 'error', '-nostdin', '-i', str(self.video), '-an', '-c:v', 'copy',
                        str(silent)], check=True, env={'PATH': os.environ['PATH']})
        for video in (playlist, silent, self.directory, self.long, self.base + '/remote.mp4'):
            with self.subTest(video=video):
                self.assertEqual(self.run_cli(video=video, ok=False), [])
        for args in (['--start', '2'], ['--end', '4'], ['--start', 'nan', '--end', '2'],
                     ['--start', '-1', '--end', '2'], ['--start', '1', '--end', '601.1'],
                     ['--start', '601', '--end', '603'], ['--base-url', self.base + '?query=1']):
            self.assertEqual(self.run_cli(*args, video=self.long, ok=False), [])
        self.assertEqual(self.run_cli(key='', ok=False), [])
        request, = self.run_cli('--start', '561', '--end', '602', video=self.long,
                                 replies=[(200, completed(ANSWER))])
        times = self.check_frames(request['input'][0], 561, 602, rate=1)
        self.assertGreater(times[-1], 590)


if __name__ == '__main__':
    unittest.main()
