export const simulationLimits = {
  requests: { min: 1, max: 1000 },
  averageInput: { min: 1, max: 10000000 },
  reusablePct: { min: 0, max: 100 },
  severityPct: { min: 1, max: 100 }
}

type SimulationField = keyof typeof simulationLimits
type Scenario = Record<SimulationField, number> & { lossPct: number }

export function invalidSimulationField(key: SimulationField, value: number) {
  const { min, max } = simulationLimits[key]
  return !Number.isInteger(value) || value < min || value > max
}

interface SimulatedRequest {
  input: number
  reused: number
  lost: number
  stage: 'cold' | 'warm' | 'interrupted' | 'recovered'
  cumulativeRate: number
}

// A target is a benchmark, never a source of simulated cache hits.
export function simulateCachePlan(options: Scenario) {
  const { requests, averageInput, reusablePct, severityPct, lossPct } = options
  if (!Number.isFinite(lossPct) || lossPct < 0 || lossPct > 100) return null
  const keys = Object.keys(simulationLimits) as SimulationField[]
  if (keys.some(key => invalidSimulationField(key, options[key]))) return null

  const rows: SimulatedRequest[] = []
  const followUps = requests - 1
  const interruptions = Math.round(followUps * lossPct / 100)
  let input = 0
  let reused = 0
  let lost = 0
  let recoveries = 0
  let events = 0
  for (let i = 0; i < requests; i++) {
    // Symmetric integer offsets preserve the exact mean, including even session lengths.
    const offset = followUps ? Math.trunc((2 * i - followUps) * averageInput / (10 * followUps)) : 0
    const size = averageInput + offset
    const previous = rows[i - 1]
    // Each request rewrites its complete prefix, even if its own read was interrupted.
    const available = Math.min(previous?.input ?? 0, Math.floor(size * reusablePct / 100))
    const interrupted = i > 0 && Math.round(i * interruptions / followUps) > events
    if (interrupted) events++
    const missed = interrupted ? Math.ceil(available * severityPct / 100) : 0
    const recovered = !interrupted && previous?.lost > 0
    if (recovered) recoveries++
    input += size
    reused += available - missed
    lost += missed
    rows.push({
      input: size,
      reused: available - missed,
      lost: missed,
      stage: !i ? 'cold' : interrupted ? 'interrupted' : recovered ? 'recovered' : 'warm',
      cumulativeRate: 100 * reused / input
    })
  }
  return {
    rows, input, reused, lost, interruptions: events, recoveries,
    rate: 100 * reused / input,
    ceiling: 100 * (reused + lost) / input
  }
}
