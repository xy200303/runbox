import type { ComponentProps } from 'react'
import { Menu as MenuPrimitive } from '@base-ui/react/menu'
import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'

export const DropdownMenu = MenuPrimitive.Root
export const DropdownMenuTrigger = MenuPrimitive.Trigger
export const DropdownMenuRadioGroup = MenuPrimitive.RadioGroup

const panel =
  'box-border max-h-[var(--available-height)] min-w-48 max-w-[min(22rem,90vw)] overflow-auto overscroll-contain rounded-xl border border-solid border-border/90 bg-popover p-1 font-sans text-sm text-popover-foreground shadow-[0_12px_32px_-8px_rgb(15_23_42/0.18),0_4px_12px_-4px_rgb(15_23_42/0.08)] outline-none dark:shadow-[0_16px_36px_-8px_rgb(0_0_0/0.62),0_4px_12px_-4px_rgb(0_0_0/0.4)]'
const row =
  'flex box-border min-h-11 cursor-pointer touch-manipulation items-center gap-2.5 rounded-lg px-2.5 py-2 text-foreground no-underline outline-none transition-colors select-none pointer-fine:min-h-9 pointer-fine:py-1.5 data-[disabled]:pointer-events-none data-[disabled]:opacity-50 data-[highlighted]:bg-muted [overflow-wrap:anywhere] [&_svg]:size-4 [&_svg]:shrink-0'

export type DropdownMenuContentProps = MenuPrimitive.Popup.Props &
  Pick<
    MenuPrimitive.Positioner.Props,
    'align' | 'alignOffset' | 'side' | 'sideOffset' | 'collisionPadding'
  >

export function DropdownMenuContent({
  className,
  align = 'start',
  alignOffset = 0,
  side = 'bottom',
  sideOffset = 6,
  collisionPadding = 8,
  ...props
}: DropdownMenuContentProps) {
  return (
    <MenuPrimitive.Portal>
      <MenuPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        collisionPadding={collisionPadding}
        className="z-[1150] outline-none"
      >
        <MenuPrimitive.Popup
          data-slot="floating-content"
          className={cn(panel, className)}
          {...props}
        />
      </MenuPrimitive.Positioner>
    </MenuPrimitive.Portal>
  )
}

export function DropdownMenuItem({
  className,
  ...props
}: Omit<MenuPrimitive.Item.Props, 'onSelect'>) {
  return <MenuPrimitive.Item className={cn(row, className)} {...props} />
}

export function DropdownMenuRadioItem({
  className,
  children,
  closeOnClick = true,
  ...props
}: Omit<MenuPrimitive.RadioItem.Props, 'onSelect'>) {
  return (
    <MenuPrimitive.RadioItem closeOnClick={closeOnClick} className={cn(row, className)} {...props}>
      {children}
      <span className="ml-auto inline-flex w-4 shrink-0">
        <MenuPrimitive.RadioItemIndicator>
          <Check aria-hidden="true" />
        </MenuPrimitive.RadioItemIndicator>
      </span>
    </MenuPrimitive.RadioItem>
  )
}

export function DropdownMenuCheckboxItem({
  className,
  children,
  ...props
}: Omit<MenuPrimitive.CheckboxItem.Props, 'onSelect'>) {
  return (
    <MenuPrimitive.CheckboxItem className={cn(row, className)} {...props}>
      <span className="inline-flex w-4 shrink-0">
        <MenuPrimitive.CheckboxItemIndicator>
          <Check aria-hidden="true" />
        </MenuPrimitive.CheckboxItemIndicator>
      </span>
      {children}
    </MenuPrimitive.CheckboxItem>
  )
}

export function DropdownMenuLabel({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="dropdown-menu-label"
      role="presentation"
      className={cn('px-3 py-1.5 text-xs font-semibold text-muted-foreground', className)}
      {...props}
    />
  )
}

export function DropdownMenuSeparator({ className, ...props }: MenuPrimitive.Separator.Props) {
  return (
    <MenuPrimitive.Separator
      data-slot="dropdown-menu-separator"
      className={cn('mx-1 my-1 h-px bg-border', className)}
      {...props}
    />
  )
}
