const menu = document.querySelector<HTMLButtonElement>('#menu')!
const nav = document.querySelector('#nav')!
function toggleMenu(visible: boolean) {
  menu.setAttribute('aria-expanded', String(visible))
  nav.classList.toggle('open', visible)
}
menu.onclick = () => toggleMenu(!nav.classList.contains('open'))
document.addEventListener('click', event => {
  if (!menu.contains(event.target as Node)) toggleMenu(false)
})
document.addEventListener('keydown', event => {
  if (event.key === 'Escape') toggleMenu(false)
})

const template = document.querySelector<HTMLTemplateElement>('#copy-template')!
document.querySelectorAll<HTMLElement>('[data-copy], .prose pre').forEach(block => {
  const code = block.querySelector('code')!
  if (block.tagName === 'PRE') {
    if (block.closest('[data-copy]')) return
    const wrapper = document.createElement('div')
    wrapper.className = 'snippet'
    block.before(wrapper)
    wrapper.append(block)
    block = wrapper
  }
  const button = template.content.firstElementChild!.cloneNode(true) as HTMLButtonElement
  const status = button.querySelector('span')!
  let timer: number
  button.onclick = async () => {
    window.clearTimeout(timer)
    try {
      await navigator.clipboard.writeText(code.textContent!.trimEnd())
      button.classList.add('copied')
      status.textContent = '已复制'
    } catch {
      const range = document.createRange()
      range.selectNodeContents(code)
      const selection = window.getSelection()
      selection?.removeAllRanges()
      selection?.addRange(range)
      status.textContent = '请手动复制'
    }
    timer = window.setTimeout(() => {
      button.classList.remove('copied')
      status.textContent = ''
    }, 1700)
  }
  block.append(button)
})
