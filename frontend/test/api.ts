import { spyOn } from 'bun:test'
import { nextTick } from 'vue'
import { api } from '../src/services/api'

type Answer = unknown | ((...args: never[]) => unknown)

// Answers calls of the API. `calls` lists the calls of the functions in `recorded`.
export const fakeApi = (answers: Record<string, Answer>, recorded: string[] = []) => {
  const calls: unknown[][] = []
  const spies = Object.entries(answers).map(([name, answer]) =>
    spyOn(api, name as keyof typeof api).mockImplementation((async (...args: never[]) => {
      if (recorded.includes(name)) calls.push([name, ...JSON.parse(JSON.stringify(args))])
      return typeof answer === 'function' ? answer(...args) : structuredClone(answer)
    }) as never)
  )
  return { calls, restore: () => spies.forEach(spy => spy.mockRestore()) }
}

// Until the answers have arrived and are shown.
export const settle = async () => {
  for (let i = 0; i < 25; i++) await nextTick()
}
