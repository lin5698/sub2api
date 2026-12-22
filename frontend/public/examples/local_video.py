#!/usr/bin/env python3
r"""Analyze a local video with Sub2API. Requires ffmpeg and ffprobe on PATH.

Set SUB2API_API_KEY in your environment, then run:
  python3 local_video.py sample.mp4 --base-url https://example.com/v1 \
    --model gpt-6.3-astra --mode local_seek --question 'What happens after the bell?'

Choose 0.1–600 seconds with --start 600 --end 690, or omit both for a short video.
local_av sends audio and up to 24 frames in one request. local_seek sends audio
twice and samples up to 8 frames in one model-selected interval of up to 30 s.
The original video stays local. Use only a trusted HTTPS endpoint.
"""

import argparse
import base64
import http.client
import io
import json
import math
import os
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import urlsplit
import wave


TOOL = {
    'type': 'function', 'name': 'read_local_frames', 'strict': True,
    'description': 'Read one interval of up to 30 seconds in the clip. Use original absolute seconds.',
    'parameters': {
        'type': 'object', 'additionalProperties': False,
        'properties': {'start_seconds': {'type': 'number'}, 'end_seconds': {'type': 'number'}},
        'required': ['start_seconds', 'end_seconds'],
    },
}


def text(value):
    return {'type': 'input_text', 'text': value}


def data_url(mime, data):
    return f'data:{mime};base64,' + base64.b64encode(data).decode('ascii')


def run_media(program, *args):
    return subprocess.run([program, '-v', 'error', '-protocol_whitelist', 'file', *args],
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, timeout=300, check=True).stdout


def open_video(path, start, end):
    formats = {'.mp4': 'mov', '.mov': 'mov', '.m4v': 'mov', '.webm': 'matroska', '.mkv': 'matroska'}
    if not path.is_file() or path.suffix.lower() not in formats:
        raise SystemExit('Choose a local MP4, MOV, M4V, WebM or MKV file with audio.')
    # Force a container demuxer so a renamed playlist cannot open other files or URLs.
    source = ['-f', formats[path.suffix.lower()], '-i', str(path.resolve())]
    fields = 'stream=codec_type,start_time,duration:stream_disposition=attached_pic:format=start_time,duration'
    info = json.loads(run_media('ffprobe', '-show_entries', fields, '-of', 'json', *source))
    tracks = [s for s in info['streams'] if not s['disposition']['attached_pic']]
    video = next((s for s in tracks if s['codec_type'] == 'video'), None)
    audio = next((s for s in tracks if s['codec_type'] == 'audio'), None)
    if not video or not audio:
        raise SystemExit('Both a video track and an audio track are required.')
    origin = float(info['format'].get('start_time', 0))
    duration = float(info['format']['duration'])
    if 'duration' in video:
        duration = float(video.get('start_time', origin)) - origin + float(video['duration'])
    if start is None and end is None:
        start, end = 0, duration
    if (start is None or end is None or not math.isfinite(duration) or not 0 <= start < end <= duration
            or not 0.1 <= round(end - start, 9) <= 600):
        raise SystemExit('Select 0.1–600 seconds within the video using --start and --end together.')
    audio_start = float(audio.get('start_time', origin)) - origin
    if audio_start >= end or ('duration' in audio and audio_start + float(audio['duration']) <= start):
        raise SystemExit('The selected interval contains no audio.')
    return source, start, end


def audio_part(source, start, end):
    # Keep any leading gap between the selected start and the first audio sample.
    pcm = run_media('ffmpeg', '-xerror', '-ss', str(start), *source, '-t', str(end - start),
                    '-map', '0:a:0', '-ac', '1', '-af', 'aresample=16000:async=1:first_pts=0',
                    '-ar', '16000', '-f', 's16le', 'pipe:1')
    if not pcm:
        raise SystemExit('The selected interval contains no audio.')
    # WAV carries no timestamps. Keep the end of the video interval when its audio track ends early.
    size = 2 * round((end - start) * 16000)
    pcm = pcm[:size].ljust(size, b'\x00')
    buffer = io.BytesIO()
    with wave.open(buffer, 'wb') as wav:
        wav.setparams((1, 2, 16000, 0, 'NONE', ''))
        wav.writeframes(pcm)
    return {'type': 'input_audio', 'audio_url': data_url('audio/wav', buffer.getvalue())}


def frame_parts(source, start, end, count):
    step = (end - start) / count
    # Keep the first real frame in each time bucket. Name JPEGs by their PTS in
    # microseconds relative to the clip to avoid overflowing FFmpeg's filename counter.
    origin = round(start * 1_000_000)
    filters = (f"select='gte(t,{start})*lt(t,{end})*(isnan(prev_selected_t)+"
               f"gt(floor((t-{start})/{step}),floor((prev_selected_t-{start})/{step})))',"
               "scale='min(iw,768)':'min(ih,768)':force_original_aspect_ratio=decrease,"
               f'settb=1/1000000,setpts=PTS-{origin}')
    parts = []
    with tempfile.TemporaryDirectory() as directory:
        run_media('ffmpeg', '-xerror', '-copyts', '-start_at_zero', '-ss', str(start),
                  '-t', str(end - start), *source, '-map', '0:V:0', '-vf', filters,
                  '-frames:v', str(count), '-fps_mode', 'passthrough', '-enc_time_base', '1:1000000',
                  '-frame_pts', '1', '-q:v', '3', str(Path(directory) / '%d.jpg'))
        for path in sorted(Path(directory).glob('*.jpg'), key=lambda p: int(p.stem)):
            stamp = (origin + int(path.stem)) / 1_000_000
            if not start <= stamp < end:
                raise SystemExit('A decoded frame falls outside the requested interval.')
            parts.append(text(f'Frame at {stamp} s'))
            parts.append({'type': 'input_image', 'image_url': data_url('image/jpeg', path.read_bytes())})
    if not parts:
        raise SystemExit('No frames in the selected interval.')
    return parts


def endpoint(base_url):
    url = urlsplit(base_url)
    path = url.path.rstrip('/')
    if (not url.hostname or url.username is not None or url.query or url.fragment
            or not path.endswith('/v1') or path.startswith('//') or '\\' in path):
        raise SystemExit('Supply the site base URL ending in /v1 without credentials or query parameters.')
    if url.scheme == 'https':
        client = http.client.HTTPSConnection
    elif url.scheme == 'http' and url.hostname in ('localhost', '127.0.0.1', '::1'):
        client = http.client.HTTPConnection
    else:
        raise SystemExit('HTTPS is required except for a local loopback server.')
    return client(url.hostname, url.port, timeout=300), path + '/responses'


def unique_fields(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise SystemExit('Duplicate JSON field in the response.')
    return result


def respond(api, key, body):
    # http.client never follows a redirect or forwards the Authorization header.
    connection, path = api
    try:
        connection.request('POST', path, json.dumps(body).encode(),
                           {'Authorization': 'Bearer ' + key, 'Content-Type': 'application/json'})
        response = connection.getresponse()
        if response.status != 200:
            raise SystemExit(f'Responses returned HTTP {response.status}.')
        data = json.loads(response.read(), object_pairs_hook=unique_fields)
    finally:
        connection.close()
    if data['status'] != 'completed' or data.get('error') is not None or not isinstance(data['output'], list):
        raise SystemExit('Responses did not complete successfully.')
    if any(item.get('status', 'completed') != 'completed' for item in data['output']):
        raise SystemExit('Incomplete response item.')
    return [item for item in data['output'] if item['type'] != 'reasoning']


def read_call(output, start, end):
    calls = [item for item in output if item['type'] != 'message']
    if len(calls) != 1 or calls[0]['type'] != 'function_call' or calls[0]['name'] != TOOL['name']:
        raise SystemExit('Expected exactly one read_local_frames function call.')
    call = {field: calls[0][field] for field in ('type', 'name', 'arguments', 'call_id')}
    if (not all(isinstance(value, str) and value.strip() for value in call.values())
            or len(call['arguments']) > 1024 or not call['call_id'].isprintable()
            or any(c.isspace() for c in call['call_id'])):
        raise SystemExit('Invalid function call.')
    args = json.loads(call['arguments'], object_pairs_hook=unique_fields)
    if not isinstance(args, dict) or set(args) != {'start_seconds', 'end_seconds'}:
        raise SystemExit('Expected only start_seconds and end_seconds.')
    a, b = args['start_seconds'], args['end_seconds']
    if any(type(x) not in (int, float) for x in (a, b)) or not start <= a < b <= end or b - a > 30:
        raise SystemExit('Invalid or out-of-range frame interval.')
    return call, a, b


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('video', type=Path)
    parser.add_argument('--base-url', required=True)
    parser.add_argument('--model', required=True)
    parser.add_argument('--mode', choices=['local_av', 'local_seek'], required=True)
    parser.add_argument('--question', required=True)
    parser.add_argument('--start', type=float, help='First original second, inclusive')
    parser.add_argument('--end', type=float, help='Last original second, exclusive')
    args = parser.parse_args()
    key = os.environ.pop('SUB2API_API_KEY', '').strip()  # Keep the key out of FFmpeg's environment.
    if not key or not args.question.strip() or not args.model.strip():
        raise SystemExit('Set SUB2API_API_KEY and supply a model and a question.')
    api = endpoint(args.base_url)
    source, start, end = open_video(args.video, args.start, args.end)
    content = [text(f'Audio covers [{start}, {end}) s in the original video. {args.question}'),
               audio_part(source, start, end)]
    body = {'model': args.model, 'store': False, 'stream': False,
            'metadata': {'sub2api_media_mode': args.mode}, 'input': [{'role': 'user', 'content': content}]}
    if args.mode == 'local_av':
        content.extend(frame_parts(source, start, end, min(24, math.ceil(end - start))))
    else:
        content.append(text('Listen, then choose one relevant interval of at most 30 seconds within the clip. '
                            'Call read_local_frames once using absolute seconds in the original video.'))
        body.update(tools=[TOOL], tool_choice='required', parallel_tool_calls=False)
        call, a, b = read_call(respond(api, key, body), start, end)
        frames = frame_parts(source, a, b, min(8, max(4, math.ceil(2 * (b - a)))))
        body['input'].extend([
            call,
            {'type': 'function_call_output', 'call_id': call['call_id'],
             'output': f'Frames from [{a}, {b}) s follow in the next message.'},
            {'role': 'user', 'content': frames + [text('Answer the original question using the audio and frames.')]},
        ])
        body['tool_choice'] = 'none'
    output = respond(api, key, body)
    if any(item['type'] != 'message' for item in output):
        raise SystemExit('Unexpected tool call or response item in the final answer.')
    answer = '\n'.join(part['text'] for item in output for part in item['content'] if part['type'] == 'output_text')
    if not answer.strip():
        raise SystemExit('No text answer was returned.')
    print(answer)


if __name__ == '__main__':
    try:
        main()
    except (subprocess.SubprocessError, FileNotFoundError):
        raise SystemExit('Media extraction failed. Check ffmpeg, ffprobe and the video/audio tracks.')
    except (OSError, http.client.HTTPException):
        raise SystemExit('File or network operation failed.')
    except (ValueError, KeyError, TypeError, AttributeError, RecursionError, OverflowError):
        raise SystemExit('Invalid URL, media information or Responses data.')
