import { createRoot } from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { cache } from './api'
import { App } from './app/app'
import { themeCss } from './theme/colors'
import { getPalette, subscribePalette } from './theme/palette'
import '@fontsource/ibm-plex-mono/latin-400.css'
import './styles/index.css'
import './styles/runbox.css'

const themeSheet = document.createElement('style')
function applyPalette() {
  const palette = getPalette()
  document.documentElement.dataset.palette = palette.id
  themeSheet.textContent = themeCss(palette.sample)
}

try {
  const dark = localStorage.getItem('runbox.theme') === 'dark'
  document.documentElement.dataset.theme = dark ? 'dark' : 'light'
  document.documentElement.classList.toggle('dark', dark)
} catch {
  document.documentElement.dataset.theme = 'light'
}

applyPalette()
document.head.append(themeSheet)
subscribePalette(applyPalette)

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={cache}>
    <App />
  </QueryClientProvider>
)
