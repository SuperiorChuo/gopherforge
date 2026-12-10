export interface CsvColumn<T> {
  header: string
  value: (row: T) => unknown
}

function escapeCsvCell(raw: unknown): string {
  if (raw === null || raw === undefined) return ''
  let str = String(raw)
  // Guard against spreadsheet formula injection (CSV injection).
  if (/^[=+\-@\t\r]/.test(str)) {
    str = `'${str}`
  }
  if (/[",\r\n]/.test(str)) {
    return `"${str.replace(/"/g, '""')}"`
  }
  return str
}

/**
 * Exports rows as a UTF-8 BOM CSV file (opens cleanly in Excel with CJK text).
 */
export function downloadCsv<T>(filename: string, columns: CsvColumn<T>[], rows: T[]): void {
  const headerLine = columns.map((c) => escapeCsvCell(c.header)).join(',')
  const bodyLines = rows.map((row) => columns.map((c) => escapeCsvCell(c.value(row))).join(','))
  const content = '\uFEFF' + [headerLine, ...bodyLines].join('\r\n') + '\r\n'
  const blob = new Blob([content], { type: 'text/csv;charset=utf-8;' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename.endsWith('.csv') ? filename : `${filename}.csv`
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}
