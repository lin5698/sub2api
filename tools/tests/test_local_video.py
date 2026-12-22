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
from unittest.mock import patch
import wave


SCRIPT = Path(__file__).resolve().parents[2] / 'frontend/public/examples/local_video.py'
QUESTION = 'What happens after the sound?'
ANSWER = {'type': 'message', 'content': [{'type': 'output_text', 'text': 'A triangle.'}]}
CALL = {'type': 'function_call', 'name': 'read_local_frames', 'call_id': 'call_1',
        'arguments': '{"start_seconds":2.11,"end_seconds":4.2}'}


def completed(*items):
    return {'status': 'completed', 'output': items}


def event(kind, **fields):
    return ('data: ' + json.dumps({'type': kind, **fields}, ensure_ascii=False) + '\n\n').encode()


class Handler(http.server.BaseHTTPRequestHandler):
    def respond(self):
        data = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        self.server.requests.append((self.command, self.path, self.headers, json.loads(data or b'{}')))
        status, reply = self.server.replies.pop(0) if self.server.replies else (500, {})
        if callable(reply):
            self.protocol_version = 'HTTP/1.1'
        self.send_response(status)
        if status in (302, 307):
            self.send_header('Location', '/redirected')
        if isinstance(reply, bytes) or callable(reply):
            self.send_header('Content-Type', 'text/event-stream; charset=utf-8')
        if callable(reply):
            self.send_header('Transfer-Encoding', 'chunked')
            self.send_header('Connection', 'close')
        self.end_headers()
        if callable(reply):
            def chunk(data):
                self.wfile.write(b'%x\r\n%s\r\n' % (len(data), data))
                self.wfile.flush()
            reply(chunk)
            chunk(b'')
        else:
            self.wfile.write(reply if isinstance(reply, bytes) else json.dumps(reply).encode())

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
                api_path='/v1/responses', stdout=None):
        self.server.requests = []
        self.server.replies = list(replies)
        result = subprocess.run([
            sys.executable, '-B', str(SCRIPT), str(video or self.video), '--base-url', self.base,
            '--model', 'gpt-6.3-astra', '--mode', mode, '--question', QUESTION, *options,
        ], env={'PATH': '' if mode == 'mp4_audio' else os.environ['PATH'], 'SUB2API_API_KEY': key},
           capture_output=True, text=True, timeout=90)
        self.assertEqual(result.returncode == 0, ok, result.stderr)
        self.assertNotIn('Traceback', result.stderr)
        for private in ('test-only', 'private-error', self.video.name):
            self.assertNotIn(private, result.stdout + result.stderr)
        if stdout is None:
            stdout = 'A triangle.\n' if ok else ''
        self.assertEqual(result.stdout, stdout)
        bodies = []
        for method, path, headers, body in self.server.requests:
            self.assertEqual((method, path), ('POST', api_path))
            self.assertEqual(headers.get('Authorization'), 'Bearer test-only')
            self.assertEqual(headers.get_content_type(), 'application/json')
            self.assertEqual(body['model'], 'gpt-6.3-astra')
            if mode == 'mp4_audio':
                self.assertNotIn('metadata', body)
                self.assertIn('entire MP4', result.stderr)
                self.assertIn('video frames', result.stderr)
            else:
                self.assertEqual(body['metadata'], {'sub2api_media_mode': mode})
            self.assertIs(body['store'], False)
            self.assertIs(body['stream'], '--stream' in options)
            if body['stream']:
                self.assertEqual(headers.get('Accept'), 'text/event-stream')
            self.assertNotIn('previous_response_id', body)
            self.assertNotIn(self.video.name, json.dumps(body))
            self.assertNotIn('test-only', json.dumps(body))
            bodies.append(body)
        return bodies

    def test_mp4_audio_sends_the_original_file_without_media_tools(self):
        request, = self.run_cli(mode='mp4_audio', replies=[(200, completed(ANSWER))])
        self.assertEqual(set(request), {'model', 'input', 'store', 'stream'})
        message, = request['input']
        self.assertEqual(message['role'], 'user')
        question, audio = message['content']
        self.assertEqual(question, {'type': 'input_text', 'text': QUESTION})
        self.assertEqual(audio['type'], 'input_audio')
        prefix, encoded = audio['audio_url'].split(',')
        self.assertEqual(prefix, 'data:audio/mp4;base64')
        self.assertEqual(base64.b64decode(encoded, validate=True), self.video.read_bytes())

    def test_mp4_audio_rejects_ranges_and_invalid_files_before_upload(self):
        empty = self.directory / 'empty.mp4'
        empty.touch()
        renamed = self.directory / 'other.mov'
        renamed.write_bytes(self.video.read_bytes())
        for path in (empty, renamed, self.directory, self.base + '/sample.mp4'):
            with self.subTest(path=path):
                self.assertEqual(self.run_cli(mode='mp4_audio', video=path, ok=False), [])
        for options in (['--start', '0'], ['--end', '1'], ['--start', '0', '--end', '1']):
            with self.subTest(options=options):
                self.assertEqual(self.run_cli(*options, mode='mp4_audio', ok=False), [])

    def test_mp4_audio_rejects_oversize_before_reading(self):
        # The next base64 quartet would push the 22-byte URL prefix plus payload over 50 MiB.
        large = self.directory / 'large.mp4'
        with large.open('wb') as f:
            f.truncate(39_321_583)
        argv = [str(SCRIPT), str(large), '--base-url', self.base, '--mode', 'mp4_audio',
                '--model', 'gpt-6.3-astra', '--question', QUESTION]
        main = runpy.run_path(str(SCRIPT))['main']
        with patch.object(sys, 'argv', argv), patch.object(os, 'environ', {'SUB2API_API_KEY': 'test-only'}), \
                patch.object(Path, 'open', side_effect=AssertionError('Oversize file opened')), \
                self.assertRaisesRegex(SystemExit, '50 MiB'):
            main()

    def test_stream_modes_and_completed_snapshot(self):
        reply = (event('response.reasoning_text.delta', delta='private-error') +
                 event('response.output_text.delta', delta='A ') +
                 event('response.output_text.delta', delta='triangle.') +
                 event('response.output_text.done', text='A triangle.') +
                 event('response.output_item.done', item=ANSWER) +
                 event('response.completed', response=completed(ANSWER)) + b'data: [DONE]\n\n')
        audio, = self.run_cli('--stream', mode='mp4_audio', replies=[(200, reply)])
        self.assertEqual(set(audio), {'model', 'stream', 'store', 'input'})
        url = audio['input'][0]['content'][1]['audio_url']
        self.assertEqual(url, 'data:audio/mp4;base64,' + base64.b64encode(self.video.read_bytes()).decode())
        local, = self.run_cli('--stream', '--start', '1.1', '--end', '4.2', replies=[(200, reply)])
        self.assertNotIn('tools', local)
        message, = local['input']
        self.check_audio(message, 3.1)
        self.check_frames(message, 1.1, 4.2)
        self.assertEqual(self.run_cli('--stream', mode='local_seek', ok=False), [])

    def test_stream_flushes_split_utf8_before_completion(self):
        release = threading.Event()
        expired = threading.Event()
        first = '声音🎵'.encode()

        def send(chunk):
            chunk(b': keepalive\r\n\r\nid: 7\r\nevent: response.output_text.delta\r\n'
                  b'data: {"type":"response.output_text.delta",\r\n: comment\r\ndata:"delta":"' + first[:1])
            chunk(first[1:] + b'"}\r\n\r\n')
            if not release.wait(5):
                expired.set()
            chunk(event('response.output_text.delta', delta=' 好') +
                  event('response.completed', response=completed()).rstrip())

        self.server.requests = []
        self.server.replies = [(200, send)]
        with subprocess.Popen([
            sys.executable, '-B', str(SCRIPT), str(self.video), '--base-url', self.base,
            '--model', 'gpt-6.3-astra', '--mode', 'mp4_audio', '--question', QUESTION, '--stream',
        ], stdout=subprocess.PIPE, stderr=subprocess.PIPE,
           env={'PATH': '', 'SUB2API_API_KEY': 'test-only', 'PYTHONIOENCODING': 'utf-8'}) as proc:
            try:
                self.assertEqual(proc.stdout.read(len(first)), first)
                self.assertFalse(expired.is_set(), 'first delta was buffered until completion')
            finally:
                release.set()
            remaining, errors = proc.communicate(timeout=10)
            self.assertEqual(proc.returncode, 0, errors)
            self.assertEqual(remaining.decode().replace('\r\n', '\n'), ' 好\n')
            self.assertNotIn(b'test-only', errors)
        self.assertEqual(len(self.server.requests), 1)

    def test_stream_snapshot_fallbacks(self):
        for reply in (event('response.completed', response=completed(ANSWER)).replace(b'\n', b'\r'),
                      event('response.output_item.done', item=ANSWER) + event('response.completed', response=completed()),
                      event('response.output_text.delta', delta='A ') + event('response.completed', response=completed(ANSWER))):
            with self.subTest(reply=reply):
                self.assertEqual(len(self.run_cli('--stream', mode='mp4_audio', replies=[(200, reply)])), 1)

    def test_stream_rejects_bad_events_without_retry_or_error_echo(self):
        done = event('response.completed', response=completed(ANSWER))
        invalid = [b'data: [DONE]\n\n', b'data: {private-error}\n\n', b'data: "\xff"\n\n',
                   b'event: error\ndata: {"message":"private-error"}\n\n',
                   b'event: error\n' + done, b'data: {"type":"error","type":"response.created"}\n\n',
                   event('response.output_text.delta', delta=123),
                   event('response.created', error={'message': 'private-error'}),
                   event('response.output_item.done', item=CALL)]
        for name in ('error', 'response.error', 'response.failed', 'response.incomplete',
                     'response.cancelled', 'response.canceled'):
            invalid.append(event(name, message='private-error'))
        for data in (completed(), completed(CALL), {'output': [ANSWER]}, completed(dict(ANSWER, status='incomplete')),
                     dict(completed(ANSWER), error={'message': 'private-error'}),
                     dict(completed(ANSWER), incomplete_details={}), dict(completed(ANSWER), status='failed')):
            invalid.append(event('response.completed', response=data))
        for bad in invalid:
            with self.subTest(bad=bad):
                requests = self.run_cli('--stream', mode='mp4_audio', replies=[(200, bad + done)], ok=False)
                self.assertEqual(len(requests), 1)
        for status in (200, 307, 503):
            with self.subTest(status=status):
                requests = self.run_cli('--stream', mode='mp4_audio', replies=[(status, completed(ANSWER))], ok=False)
                self.assertEqual(len(requests), 1)

    def test_stream_rejects_missing_or_unsuccessful_terminal_after_text(self):
        first = event('response.output_text.delta', delta='partial')
        for end in (b'', b'data: [DONE]\n\n', event('response.incomplete', message='private-error'),
                    event('response.completed', response=completed(ANSWER)),  # Contradicts the preview.
                    event('response.completed', response={'status': 'completed', 'output': {}})):
            with self.subTest(end=end):
                requests = self.run_cli('--stream', mode='mp4_audio', replies=[(200, first + end)],
                                        ok=False, stdout='partial')
                self.assertEqual(len(requests), 1)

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
