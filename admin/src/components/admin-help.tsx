import type { ReactNode } from 'react'
import { Info } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { useUI } from '@/ui'

export function AdminHelp({ children }: { children: ReactNode }) {
  const { t } = useUI()
  const label = t('查看说明', 'Help')
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="icon"
            className="pointer-fine:size-8"
            aria-label={label}
            title={label}
          />
        }
      >
        <Info />
      </PopoverTrigger>
      <PopoverContent align="end" className="max-w-80 px-3.5 py-2.5 text-sm leading-relaxed">
        {children}
      </PopoverContent>
    </Popover>
  )
}
