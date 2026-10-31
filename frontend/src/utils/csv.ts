export const formatCSVRow = (fields: string[]): string =>
  fields.map(value => `"${value.replace(/"/g, '""')}"`).join(',')
