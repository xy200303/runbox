import { ChevronDown, Palette } from 'lucide-react'
import { palettes, usePalette } from '@/theme/palette'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useUI } from '@/ui'

export function PaletteMenu({ showName = false }: { showName?: boolean }) {
  const { t, zh } = useUI()
  const { palette, select } = usePalette()
  const title = t('主题色', 'Theme color')
  const currentLabel = zh ? palette.zh : palette.en

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          showName ? (
            <Button
              variant="outline"
              className="w-36 justify-between"
              aria-label={title + ' · ' + currentLabel}
            />
          ) : (
            <Button
              variant="ghost"
              size="icon"
              className="pointer-fine:size-9"
              aria-label={title}
              title={title}
            />
          )
        }
      >
        <Palette className="text-primary" />
        {showName && (
          <>
            {currentLabel}
            <ChevronDown className="text-muted-foreground" />
          </>
        )}
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-40">
        <DropdownMenuLabel>{title}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={palette.id} onValueChange={select} aria-label={title}>
          {palettes.map(({ id, zh: labelZh, en: labelEn, sample }) => (
            <DropdownMenuRadioItem
              key={id}
              value={id}
              className="data-[checked]:bg-selection data-[checked]:text-primary"
            >
              <span
                aria-hidden="true"
                className="size-4 rounded-full ring-1 ring-foreground/10 ring-inset"
                style={{ backgroundColor: sample }}
              />
              {zh ? labelZh : labelEn}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
