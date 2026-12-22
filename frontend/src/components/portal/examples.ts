import type { PlazaModel } from '@/api/modelPlaza'
import type { LocalMode } from '@/utils/localVideo'

export const protocols = ['Responses', 'Chat Completions', 'Messages', 'Gemini', 'Images', 'Videos'] as const
export type Protocol = (typeof protocols)[number]
export const clients = ['Codex', 'Claude Code', 'Gemini CLI', 'OpenCode'] as const

export function protocolFor(m: PlazaModel): Protocol {
  if (m.pricing?.billing_mode === 'video') return 'Videos'
  if (m.platform === 'gemini') return 'Gemini'
  if (m.pricing?.billing_mode === 'image') return 'Images'
  if (m.platform === 'anthropic') return 'Messages'
  return m.platform === 'openai' ? 'Responses' : 'Chat Completions'
}

export function gatewayRoot(base: string) {
  return (base.trim() || window.location.origin).replace(/\/+$/, '').replace(/\/v1$/, '')
}

export function requestFor(protocol: Protocol, model: string, image: boolean) {
  const messages = [{ role: 'user', content: 'Hello' }]
  const prompt = 'A sailboat on a quiet lake'
  switch (protocol) {
    case 'Responses':
      return { path: '/v1/responses', body: { model, input: 'Hello' } }
    case 'Chat Completions':
      return { path: '/v1/chat/completions', body: { model, messages } }
    case 'Messages':
      return { path: '/v1/messages', body: { model, max_tokens: 256, messages } }
    case 'Gemini':
      return {
        path: '/v1beta/models/' + encodeURIComponent(model) + ':generateContent',
        body: {
          contents: [{ parts: [{ text: image ? prompt : 'Hello' }] }],
          ...(image ? { generationConfig: { responseModalities: ['TEXT', 'IMAGE'] } } : {})
        }
      }
    case 'Images':
      return { path: '/v1/images/generations', body: { model, prompt, n: 1 } }
    case 'Videos':
      return { path: '/v1/videos/generations', body: { model, prompt } }
  }
}

const shell = (value: string) => "'" + value.replace(/'/g, "'\\''") + "'"

export function example(root: string, protocol: Protocol, model: string, image: boolean, language: string) {
  const { path, body } = requestFor(protocol, model, image)
  const endpoint = root + path
  const header =
    protocol === 'Messages' ? 'x-api-key' : protocol === 'Gemini' ? 'x-goog-api-key' : 'Authorization'
  const prefix = header === 'Authorization' ? 'Bearer ' : ''
  const headers: Record<string, string> = { 'Content-Type': 'application/json' }
  if (protocol === 'Messages') headers['anthropic-version'] = '2023-06-01'
  const payload = JSON.stringify(body)
  if (language === 'curl') {
    return [
      `curl ${shell(endpoint)}`,
      ...Object.entries(headers).map(([k, v]) => `  -H "${k}: ${v}"`),
      `  -H "${header}: ${prefix}$SUB2API_API_KEY"`,
      `  -d ${shell(payload)}`
    ].join(' \\\n')
  }
  const auth = `{${JSON.stringify(headers).slice(1, -1)}, "${header}": "${prefix}" + key}`
  if (language === 'Python')
    return `import os, requests
key = os.environ["SUB2API_API_KEY"]
response = requests.post(${JSON.stringify(endpoint)},
    headers=${auth},
    json=${payload})
print(response.json())`
  return `const key = process.env.SUB2API_API_KEY
const response = await fetch(${JSON.stringify(endpoint)}, {
  method: "POST",
  headers: ${auth},
  body: JSON.stringify(${payload})
})
console.log(await response.json())`
}

export function config(root: string, client: (typeof clients)[number], model: string) {
  switch (client) {
    case 'Codex':
      return `model_provider = "sub2api"
model = ${JSON.stringify(model)}

[model_providers.sub2api]
name = "Sub2API"
base_url = ${JSON.stringify(root + '/v1')}
wire_api = "responses"
env_key = "SUB2API_API_KEY"`
    case 'Claude Code':
      return `export ANTHROPIC_BASE_URL=${shell(root)}
export ANTHROPIC_AUTH_TOKEN="$SUB2API_API_KEY"
export ANTHROPIC_MODEL=${shell(model)}`
    case 'Gemini CLI':
      return `export GOOGLE_GEMINI_BASE_URL=${shell(root)}
export GEMINI_API_KEY="$SUB2API_API_KEY"
export GEMINI_MODEL=${shell(model)}`
    case 'OpenCode':
      return JSON.stringify(
        {
          provider: {
            sub2api: {
              npm: '@ai-sdk/openai-compatible',
              name: 'Sub2API',
              options: { baseURL: root + '/v1', apiKey: '{env:SUB2API_API_KEY}' },
              models: { [model]: { name: model } }
            }
          },
          model: 'sub2api/' + model
        },
        null,
        2
      )
  }
}

export type MediaExampleMode = LocalMode | 'mp4_audio'

export function localMediaExample(root: string, model: string, question: string, mode: MediaExampleMode = 'local_seek') {
  const stream = mode === 'local_seek' ? '' : ' --stream'
  return 'python3 local_video.py sample.mp4 --base-url ' + shell(root + '/v1') +
    ' --model ' + shell(model) + ' --mode ' + mode + stream + ' --question ' + shell(question)
}

export function mediaExample(root: string, model: string, hosted: boolean) {
  const setup = `import base64, os, requests

base = ${JSON.stringify(root + '/v1')}
headers = {"Authorization": "Bearer " + os.environ["SUB2API_API_KEY"]}
model = ${JSON.stringify(model)}
`
  if (!hosted) return setup + `
with open("sample.wav", "rb") as audio:
    url = "data:audio/wav;base64," + base64.b64encode(audio.read()).decode()
response = requests.post(base + "/responses", headers=headers, json={
    "model": model, "store": False, "stream": False,
    "input": [{"role": "user", "content": [
        {"type": "input_audio", "audio_url": url},
        {"type": "input_text", "text": "Describe the sounds."}
    ]}]
})
response.raise_for_status()
print(response.json()["output"])`
  return setup + `
with open("sample.mp4", "rb") as video:
    upload = requests.post(base + "/files", headers=headers,
        data={"purpose": "user_data", "model": model}, files={"file": ("sample.mp4", video, "video/mp4")})
upload.raise_for_status()
file_id = upload.json()["id"]
try:
    response = requests.post(base + "/responses", headers=headers, json={
        "model": model, "store": False, "stream": False,
        "tools": [{"type": "video_read", "execution": "server"}],
        "input": [{"role": "user", "content": [
            {"type": "input_video_reference", "execution": "server", "file_id": file_id},
            {"type": "input_text", "text": "Summarize the scenes in order."}
        ]}]
    })
    response.raise_for_status()
    print(response.json()["output"])
finally:
    requests.delete(base + "/files/" + file_id, headers=headers).raise_for_status()`
}
