import { useSyncExternalStore } from 'react'
import { colorPresets, type PalettePreset } from './colors'

export const palettes = colorPresets

const storageKey = 'runbox.palette'
const listeners = new Set<() => void>()

function resolvePalette(id: string | null): PalettePreset {
  return palettes.find((item) => item.id === id) ?? palettes[0]
}

function readStored(): PalettePreset {
  try {
    return resolvePalette(localStorage.getItem(storageKey))
  } catch {
    return palettes[0]
  }
}

let currentPalette: PalettePreset = typeof window !== 'undefined' ? readStored() : palettes[0]

function emit() {
  for (const listener of listeners) listener()
}

export function getPalette(): PalettePreset {
  return currentPalette
}

export function selectPalette(value: string) {
  const next = resolvePalette(value)
  if (next.id === currentPalette.id) return
  currentPalette = next
  try {
    localStorage.setItem(storageKey, next.id)
  } catch {
    // Ignore storage quota errors while applying the chosen palette in memory.
  }
  emit()
}

export function subscribePalette(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function usePalette() {
  const palette = useSyncExternalStore(subscribePalette, getPalette, () => palettes[0])
  return { palette, select: selectPalette }
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (event.storageArea === localStorage && (event.key === storageKey || event.key === null)) {
      const next = resolvePalette(event.newValue)
      if (next.id !== currentPalette.id) {
        currentPalette = next
        emit()
      }
    }
  })
}
