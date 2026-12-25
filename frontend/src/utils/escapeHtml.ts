// For text handed to libraries that insert it through innerHTML (ApexCharts legend and tooltip labels).
export const escapeHtml = (value: string) => value.replace(/[&<>"']/g, ch => `&#${ch.charCodeAt(0)};`)
