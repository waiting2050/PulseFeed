// Skip speculative media downloads when requested by the device or on very slow connections.
export function conserveData(connection = globalThis.navigator?.connection) {
  return Boolean(connection?.saveData || ['slow-2g', '2g'].includes(connection?.effectiveType))
}
