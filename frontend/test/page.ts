// Shows components without a browser. Vuetify components are replaced by plain elements that show all their slots.
import { createRenderer, h, nextTick, ref, type Component, type Slots } from 'vue'
import i18n from '../src/plugins/i18n'

type Props = Record<string, unknown>

export class PageNode {
  props: Props = {}
  children: PageNode[] = []
  parent: PageNode | null = null
  // What `v-model` needs of inputs and selects. Tests emit 'update:modelValue' instead of typing.
  value: unknown = ''
  options: never[] = []
  addEventListener() {}
  scrollIntoView() {}
  getRootNode() {
    return {}
  }
  constructor(
    readonly tag: string,
    public ownText = ''
  ) {}

  // The shown text, with the white space of a browser.
  get text(): string {
    const parts = (node: PageNode): string => node.ownText + node.children.map(parts).join(' ')
    return parts(this)
      .replace(/[ \n]+/g, ' ')
      .trim()
  }

  // Elements by 'tag', '.class' or 'tag.class'.
  all(selector: string): PageNode[] {
    const [tag, ...classes] = selector.split('.')
    const own = String(this.props.class ?? '').split(' ')
    const matches = (!tag || tag === this.tag) && classes.every(name => own.includes(name))
    return [...(matches ? [this] : []), ...this.children.flatMap(child => child.all(selector))]
  }
  has(selector: string) {
    return this.all(selector).length > 0
  }
  find(selector: string, text = ''): PageNode {
    const found = this.all(selector).find(node => node.text.includes(text))
    if (!found) throw new Error(`No ${selector} ${text ? `with "${text}" ` : ''}in: ${this.text}`)
    return found
  }

  // The form of a submit button is named by its `form` attribute or is around it.
  private submit(event: unknown) {
    let node: PageNode = this
    while (node.parent && node.tag !== 'form') node = node.parent
    const form = this.props.form ? node.all('form').find(({ props }) => props.id === this.props.form) : node
    form?.call('onSubmit', event)
  }

  // Calls the listeners of this element and, as a browser does, of the elements around it.
  async click() {
    let stopped = false
    const event = {
      stopPropagation: () => {
        stopped = true
      },
      preventDefault() {}
    }
    for (let node: PageNode | null = this; node && !stopped; node = node.parent) node.call('onClick', event)
    if (this.tag === 'button' && this.props.type === 'submit') this.submit(event)
    await nextTick()
  }
  async emit(event: string, value: unknown) {
    this.call(`on${event[0].toUpperCase()}${event.slice(1)}`, value)
    await nextTick()
  }
  private call(name: string, value: unknown) {
    for (const listener of [this.props[name]].flat()) if (typeof listener === 'function') listener(value)
  }
}

const renderer = createRenderer<PageNode, PageNode>({
  createElement: tag => new PageNode(tag),
  createText: text => new PageNode('#text', text),
  createComment: () => new PageNode('#comment'),
  setText: (node, text) => (node.ownText = text),
  setElementText: (node, text) => {
    node.children = []
    node.ownText = text
  },
  patchProp: (node, key, _previous, value) => {
    node.props[key] = value
  },
  insert: (node, parent, anchor) => {
    if (node.parent) node.parent.children.splice(node.parent.children.indexOf(node), 1)
    node.parent = parent
    parent.children.splice(anchor ? parent.children.indexOf(anchor) : parent.children.length, 0, node)
  },
  remove: node => {
    node.parent?.children.splice(node.parent.children.indexOf(node), 1)
    node.parent = null
  },
  parentNode: node => node.parent,
  nextSibling: node => node.parent?.children[node.parent.children.indexOf(node) + 1] ?? null
})

const slotNodes = (slots: Slots, scope: Props) =>
  Object.entries(slots).map(([name, slot]) => h('slot', { name }, slot?.(scope)))

const tableNodes = (slots: Slots, attrs: Props) => {
  const headers = attrs.headers as { key: string }[]
  const rowProps = attrs['row-props'] as undefined | ((row: { item: unknown }) => Props)
  return [
    h('thead', slots.headers?.({ columns: headers })),
    ...(attrs.items as unknown[]).map(item =>
      h(
        'tr',
        rowProps?.({ item }),
        headers.map(({ key }) => h('td', { class: key }, slots[`item.${key}`]?.({ item })))
      )
    ),
    slots.bottom?.()
  ]
}

const vuetifyComponent = (tag: string): Component => ({
  inheritAttrs: false,
  setup: (_props, { attrs, slots, expose }) => {
    if (tag === 'v-form') expose({ validate: async () => ({ valid: true }) })
    return () => {
      if (tag === 'v-dialog' && !(attrs.modelValue ?? attrs['model-value'])) return null
      return h(
        tag,
        attrs,
        tag === 'v-data-table' ? tableNodes(slots, attrs) : slotNodes(slots, { props: {}, item: { raw: {} } })
      )
    }
  }
})
const vuetifyComponents = new Map<string, Component>()
const findVuetifyComponent = (tag: string) => {
  if (!vuetifyComponents.has(tag)) vuetifyComponents.set(tag, vuetifyComponent(tag))
  return vuetifyComponents.get(tag)
}

export const showPage = async (component: Component, props: Props = {}, slots: Record<string, () => unknown> = {}) => {
  const page = new PageNode('page')
  const shown: { instance: unknown } = { instance: null }
  const app = renderer.createApp({
    setup: () => () => h(component, { ...props, ref: instance => (shown.instance = instance) }, slots)
  })
  app.use(i18n)
  app.provide(Symbol.for('vuetify:display'), { width: ref(1440) })
  app.provide(Symbol.for('vuetify:theme'), { global: { current: ref({ dark: false }) } })
  app._context.components = new Proxy(app._context.components, {
    get: (known, name) =>
      typeof name === 'string' && name.startsWith('v-') ? findVuetifyComponent(name) : Reflect.get(known, name)
  })
  app.mount(page)
  await nextTick()
  return Object.assign(page, { app, close: () => app.unmount(), instance: shown.instance as Props })
}
