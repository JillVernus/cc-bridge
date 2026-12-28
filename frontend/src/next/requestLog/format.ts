// More digits for small amounts: most requests cost less than a cent.
export const formatCost = (cost: number) => `$${cost.toFixed(cost < 1 ? 4 : 2)}`

export const formatSeconds = (ms: number) => `${(ms / 1000).toFixed(2)}s`
