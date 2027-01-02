import { createRoot } from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { cache } from './api'
import { App } from './app/app'
import '@fontsource/ibm-plex-mono/latin-400.css'
import './styles/index.css'
import './styles/runbox.css'

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={cache}>
    <App />
  </QueryClientProvider>
)
