export function parseNDJSONChunk(
  buffer: string,
  chunk: string,
): { lines: string[]; remainder: string } {
  const combined = buffer + chunk
  const parts = combined.split(/\r?\n/)
  const remainder = parts.pop() ?? ''
  const lines = parts.map((line) => line.trim()).filter(Boolean)
  return { lines, remainder }
}
