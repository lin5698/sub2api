import type { Project, Shot } from './projects'

export function cover(shot: Shot) {
  return shot.coverIndex == null ? undefined : shot.outputs?.[shot.coverIndex]
}

// Playback and the shot list always use the exact same confirmed versions, in storyboard order.
export function storyboard(project: Project) {
  return project.shots.flatMap((shot, i) => {
    const picture = cover(shot)
    const index = shot.coverIndex
    if (!picture || index == null) return []
    return [{ number: i + 1, duration: shot.duration, prompt: shot.outputPrompts?.[index] ?? shot.prompt, candidate: index + 1, picture }]
  })
}

export function asDataURL(blob: Blob) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

export async function exportArtwork(project: Project, allowVideo: boolean) {
  const shots = [...project.shots, ...(project.recovered ?? [])].map(s => ({
    id: s.localId, prompt: s.prompt, duration: s.duration, x: s.x, y: s.y,
    confirmed: s.coverIndex, outputPrompts: s.outputPrompts,
    // External URLs may contain temporary signing parameters. Only export local media bytes.
    outputs: s.outputs?.map(url => url.startsWith('data:image/') ? url : null),
    references: s.reference_images.map(({ mime_type, data }) => ({ mime_type, data }))
  }))
  const videos = []
  if (allowVideo) {
    for (const job of Object.values(project.mediaJobs ?? {})) {
      if (job.blob) videos.push({ source: job.source, prompt: job.request.prompt, model: job.request.model, data: await asDataURL(job.blob) })
    }
  }
  return new Blob([JSON.stringify({ title: project.title, shots, videos })], { type: 'application/json' })
}
