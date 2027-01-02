import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox'
import { Check, Minus } from 'lucide-react'
import { cn } from '@/lib/utils'

export function Checkbox({ className, indeterminate, ...props }: CheckboxPrimitive.Root.Props) {
  return (
    <CheckboxPrimitive.Root
      data-slot="checkbox"
      indeterminate={indeterminate}
      className={cn(
        'group/checkbox inline-flex size-11 shrink-0 cursor-pointer appearance-none touch-manipulation items-center justify-center rounded-md border-0 bg-transparent p-0 outline-none focus-visible:ring-2 focus-visible:ring-ring data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50 pointer-fine:size-7',
        className
      )}
      {...props}
    >
      <span className="flex size-4 items-center justify-center rounded-[5px] border border-solid border-input bg-background text-primary-foreground shadow-control transition-[background-color,border-color,scale] duration-150 group-hover/checkbox:border-ring group-data-[checked]/checkbox:border-primary group-data-[checked]/checkbox:bg-primary group-data-[indeterminate]/checkbox:border-primary group-data-[indeterminate]/checkbox:bg-primary motion-safe:group-active/checkbox:scale-90 motion-reduce:transition-none">
        <CheckboxPrimitive.Indicator className="flex">
          {indeterminate ? <Minus className="size-3.5" /> : <Check className="size-3.5" />}
        </CheckboxPrimitive.Indicator>
      </span>
    </CheckboxPrimitive.Root>
  )
}
