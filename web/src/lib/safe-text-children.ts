import { cloneElement, createElement, Fragment, isValidElement, type ReactNode } from 'react'

// Wrap bare text primitives in <span> so external DOM mutations (such as Chrome
// Auto-Translate replacing a Text node with <font><font>…</font></font>) do not
// cause React's removeChild/insertBefore calls to throw NotFoundError.
export function wrapTextNodes(children: ReactNode, keyPrefix = ''): ReactNode {
  if (children == null || typeof children === 'boolean') return children
  if (typeof children === 'string' || typeof children === 'number') {
    if (typeof children === 'string' && children.trim() === '') return children
    return createElement('span', keyPrefix ? { key: `${keyPrefix}text` } : null, children)
  }
  if (!Array.isArray(children)) {
    if (isValidElement(children) && children.type === Fragment) {
      const wrapped = wrapTextNodes(
        (children.props as { children?: ReactNode }).children,
        `${keyPrefix}f.`,
      )
      return createElement(
        Fragment,
        children.key != null
          ? { key: children.key }
          : keyPrefix
            ? { key: `${keyPrefix}frag` }
            : null,
        wrapped,
      )
    }
    return children
  }

  const result: ReactNode[] = []
  let textRun: Array<string | number> = []
  let runStart = -1

  const flushRun = () => {
    if (textRun.length === 0) return
    const content = textRun.length === 1 ? textRun[0] : textRun.join('')
    if (typeof content === 'string' && content.trim() === '') {
      result.push(null)
    } else {
      result.push(createElement('span', { key: `${keyPrefix}t${runStart}` }, content))
    }
    textRun = []
    runStart = -1
  }

  for (let i = 0; i < children.length; i++) {
    const child = children[i]
    if (typeof child === 'string' || typeof child === 'number') {
      if (runStart === -1) runStart = i
      textRun.push(child)
    } else if (child == null || typeof child === 'boolean') {
      flushRun()
      result.push(null)
    } else if (Array.isArray(child)) {
      flushRun()
      result.push(wrapTextNodes(child, `${keyPrefix}a${i}.`))
    } else if (isValidElement(child) && child.type === Fragment) {
      flushRun()
      result.push(
        createElement(
          Fragment,
          { key: child.key ?? `${keyPrefix}f${i}` },
          wrapTextNodes((child.props as { children?: ReactNode }).children, `${keyPrefix}f${i}.`),
        ),
      )
    } else if (isValidElement(child)) {
      flushRun()
      result.push(child.key != null ? child : cloneElement(child, { key: `${keyPrefix}e${i}` }))
    } else {
      flushRun()
      result.push(child)
    }
  }
  flushRun()
  return result
}
