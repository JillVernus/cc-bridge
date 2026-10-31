export interface SubscriptionRequestEvent {
  id: string
  channelUid?: string
  subscriptionAccountKey?: string
  model?: string
  initialTime?: string
}

export interface ObservedSubscriptionAccount {
  key: string
  model: string
  initialTime: string
  requests: number
}

// Only requests whose creation we witnessed can identify an account; old completions cannot.
export class SubscriptionIdentification {
  private requests = new Map<string, { model: string; initialTime: string; attributed: boolean }>()
  readonly accounts = new Map<string, ObservedSubscriptionAccount>()

  observe(kind: 'created' | 'updated', event: SubscriptionRequestEvent) {
    if (kind === 'created' && event.channelUid === 'subscription:forward-proxy' && !this.requests.has(event.id)) {
      this.requests.set(event.id, {
        model: event.model ?? '',
        initialTime: event.initialTime ?? '',
        attributed: false
      })
    }
    const request = this.requests.get(event.id)
    const key = event.subscriptionAccountKey
    if (!request || request.attributed || !key || !/^(codex|claude):.+$/.test(key)) return
    request.attributed = true
    this.accounts.set(key, {
      key,
      model: request.model,
      initialTime: request.initialTime,
      requests: (this.accounts.get(key)?.requests ?? 0) + 1
    })
  }
}
