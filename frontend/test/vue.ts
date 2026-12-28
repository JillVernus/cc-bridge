// Lets tests import .vue files.
import { plugin } from 'bun'
import { compileScript, parse } from 'vue/compiler-sfc'

plugin({
  name: 'vue',
  setup(build) {
    build.onLoad({ filter: /\.vue$/ }, async ({ path }) => {
      const { descriptor, errors } = parse(await Bun.file(path).text(), { filename: path })
      if (errors.length) throw errors[0]
      const { content } = compileScript(descriptor, { id: path, inlineTemplate: true })
      return { contents: content, loader: 'ts' }
    })
  }
})
