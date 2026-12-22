import { asMarkdown, md } from 'fumapress/markdown'
import summary from '../../../docs/benchmarks/data/v0.4.0/summary.json'

const points = ([1, 2, 4, 8, 16] as const).map((clients, i) => {
  const rate = summary.load[`8-${clients}`].median_rps
  return { clients, rate: rate.toFixed(1), x: 72 + i * 103, y: 214 - rate * .29 }
})
const path = points.map(({ x, y }) => x + ' ' + y).join(' L')

export function Throughput({ lang }: { lang: 'zh' | 'en' }) {
  const en = lang === 'en'
  const title = en ? 'Throughput at eight execution slots' : '8 槽位的成功吞吐量'
  const readings = points.map(p => en
    ? `${p.clients} ${p.clients === 1 ? 'client' : 'clients'} · ${p.rate} exec/s`
    : `${p.clients} 路 · ${p.rate} exec/s`).join(en ? ', ' : '，')
  if (asMarkdown()) return md`**${title}** — ${readings}`
  return (
    <figure className="not-prose my-6 rounded-xl border bg-fd-card p-5">
      <figcaption className="flex justify-between gap-4 font-medium">
        {title}
        <span className="font-mono text-sm">exec/s</span>
      </figcaption>
      <svg viewBox="0 0 530 260" role="img" className="w-full fill-current text-sm"
           aria-label={readings}>
        {[0, 200, 400, 600].map(rate => (
          <g key={rate} transform={`translate(0 ${214 - rate * .29})`}>
            <path d="M48 0h456" stroke="var(--rb-line)" strokeDasharray="4 4" />
            <text x="35" y="5" textAnchor="end">{rate}</text>
          </g>
        ))}
        <path d={`M${path} V214 H72 Z`} fill="var(--rb-blue)" opacity=".09" />
        <path d={'M' + path} fill="none" stroke="var(--rb-blue)" strokeWidth="3" strokeLinejoin="round" />
        {points.map(({ x, y, rate, clients }) => (
          <g key={clients} textAnchor="middle">
            <circle cx={x} cy={y} r="5" stroke="var(--rb-blue)" strokeWidth="3" fill="var(--color-fd-card)" />
            <text x={x} y={y - 15} fontSize="17" fontWeight="600" fill="var(--rb-blue)">{rate}</text>
            <text x={x} y="242">{clients}{en ? (clients === 1 ? ' client' : ' clients') : ' 路'}</text>
          </g>
        ))}
      </svg>
    </figure>
  )
}
