import { asMarkdown, md } from 'fumapress/markdown'
import type { ComponentProps } from 'react'
import defaultComponents from 'fumadocs-ui/mdx'
import { Tab, Tabs } from 'fumadocs-ui/components/tabs'
import { Architecture, ExecutionFlow, Standalone } from './Architecture'
import { CallFlow } from './CallFlow'
import { Throughput } from './Throughput'
import type { MDXComponents } from 'mdx/types'

export default {
  ...defaultComponents,
  Throughput,
  Architecture,
  ExecutionFlow,
  Standalone,
  CallFlow(props: ComponentProps<typeof CallFlow>) {
    return CallFlow(props)
  },
  Tabs(props: ComponentProps<typeof Tabs>) {
    return asMarkdown() ? md`${props.children}` : <Tabs {...props} />
  },
  Tab(props: ComponentProps<typeof Tab>) {
    return asMarkdown() ? md`\n**${props.value}**\n\n${props.children}\n` : <Tab {...props} />
  },
} satisfies MDXComponents
