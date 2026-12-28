export interface PriorityPricing {
  inputPrice?: number | null
  outputPrice?: number | null
  cacheCreationPrice?: number | null
  cacheReadPrice?: number | null
  longContextTiers?: ContextPriceTier[]
}

export interface ModelPricing {
  priority?: PriorityPricing
  ultrafast?: PriorityPricing
  inputPrice: number
  outputPrice: number
  cacheCreationPrice?: number | null
  cacheReadPrice?: number | null
  description?: string
  exportToModels?: boolean
  longContextTiers?: ContextPriceTier[]
  baseRateOnly?: boolean
}

export interface ContextPriceTier {
  aboveInputTokens: number
  inputPrice?: number
  outputPrice?: number
  cacheCreationPrice?: number
  cacheReadPrice?: number
}

export interface PricingConfig {
  priceByRequestModel?: boolean
  models: Record<string, ModelPricing>
  currency: string
  source?: string
  refreshedAt?: string
}

// One row of the read-only catalog. The effective* prices are what billing
// applies: for a model with no configured cache price they are the derived
// fallbacks, flagged by the *Derived booleans.
export interface ModelCatalogEntry {
  priority?: PriorityPricing
  ultrafast?: PriorityPricing
  id: string
  description?: string
  inputPrice: number
  outputPrice: number
  cacheCreationPrice: number | null
  cacheReadPrice: number | null
  effectiveCacheCreationPrice: number
  effectiveCacheReadPrice: number
  cacheCreationDerived: boolean
  cacheReadDerived: boolean
  exportedToModelsAPI: boolean
  longContextTiers?: ContextPriceTier[]
  baseRateOnly?: boolean
}

// No currency: prices are credits, and one credit is worth one dollar.
export interface ModelCatalogResponse {
  models: ModelCatalogEntry[]
}

export interface ModelAlias {
  value: string
  description?: string
}

export interface AliasesConfig {
  messagesModels: ModelAlias[]
  responsesModels: ModelAlias[]
  geminiModels: ModelAlias[]
}
