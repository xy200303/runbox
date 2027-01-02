import { useEffect, useState } from 'react'
import { usePalette } from './palette'

export function readChartCssPalette(target: Element = document.documentElement) {
  const style = getComputedStyle(target)
  const color = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback
  return {
    primary: color('--primary', '#2e59a7'),
    warning: color('--warning', '#ca6924'),
    secondary: color('--chart-secondary', color('--success', '#057748')),
    text: color('--foreground', '#171c2e'),
    textSecondary: color('--muted-foreground', '#606a80'),
    border: color('--border', '#e2e6ef'),
    bgElevated: color('--popover', '#ffffff'),
  }
}

export type ChartCssPalette = ReturnType<typeof readChartCssPalette>

export function useChartPalette(dark: boolean): ChartCssPalette {
  const { palette } = usePalette()
  const [colors, setColors] = useState<ChartCssPalette>(() =>
    typeof document !== 'undefined'
      ? readChartCssPalette(document.documentElement)
      : {
          primary: '#2e59a7',
          warning: '#ca6924',
          secondary: '#057748',
          text: '#171c2e',
          textSecondary: '#606a80',
          border: '#e2e6ef',
          bgElevated: '#ffffff',
        }
  )

  useEffect(() => {
    const id = requestAnimationFrame(() => {
      setColors(readChartCssPalette(document.documentElement))
    })
    return () => cancelAnimationFrame(id)
  }, [dark, palette.id])

  return colors
}
