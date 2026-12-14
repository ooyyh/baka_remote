import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent, MouseEvent, PointerEvent, WheelEvent } from 'react'
import type { main } from '../../../wailsjs/go/models'
import './DesktopPage.css'

export type DesktopFrame = { frame: string; width: number; height: number; originX?: number; originY?: number; peerName: string }

type DesktopPageProps = {
  state: main.AppState | null
  viewer: main.DesktopViewerState | null
  frame: DesktopFrame | null
  notice: string
  busy: boolean
  hostStarting: boolean
  deviceCode: string
  password: string
  onDeviceCode(value: string): void
  onPassword(value: string): void
  onToggleHost(): void
  onCancelHostStart(): void
  onRotatePassword(): void
  onStartViewer(): void
  onCancelViewer(): void
  onStopViewer(): void
  onInput(input: main.DesktopInput): void
}

function Icon({ name, size = 18 }: { name: string; size?: number }) {
  const paths: Record<string, string> = {
    monitor: 'M4 4h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-6v2h3v2H7v-2h3v-2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm0 2v10h16V6H4Z',
    shield: 'M12 2 4 5v6c0 5.2 3.4 9.2 8 11 4.6-1.8 8-5.8 8-11V5l-8-3Z',
    copy: 'M8 3h11a2 2 0 0 1 2 2v13h-2V5H8V3ZM5 7h11a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2Zm0 2v10h11V9H5Z',
  }
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={paths[name] ?? paths.monitor} /></svg>
}

export default function DesktopPage(props: DesktopPageProps) {
  const { state, viewer, frame, notice, busy, hostStarting, deviceCode, password } = props
  const pressedKeys = useRef(new Set<number>())
  const lastPointerSent = useRef(Number.NEGATIVE_INFINITY)
  const [showPassword, setShowPassword] = useState(false)
  const [copied, setCopied] = useState('')

  const copyCredential = async (label: string, value: string) => {
    if (!value || value.startsWith('启动服务')) return
    try {
      await navigator.clipboard.writeText(value)
      setCopied(label)
      window.setTimeout(() => setCopied(current => current === label ? '' : current), 1600)
    } catch {
      setCopied('copy-failed')
    }
  }

  const mapPoint = (event: { clientX: number; clientY: number; currentTarget: HTMLDivElement }) => {
    if (!frame) return null
    const rect = event.currentTarget.getBoundingClientRect()
    const scale = Math.min(rect.width / frame.width, rect.height / frame.height)
    if (!scale || !Number.isFinite(scale)) return null
    const imageWidth = frame.width * scale
    const imageHeight = frame.height * scale
    const left = rect.left + (rect.width - imageWidth) / 2
    const top = rect.top + (rect.height - imageHeight) / 2
    if (event.clientX < left || event.clientX >= left + imageWidth || event.clientY < top || event.clientY >= top + imageHeight) return null
    return { x: Math.max(0, Math.min(frame.width - 1, Math.floor((event.clientX - left) / scale))), y: Math.max(0, Math.min(frame.height - 1, Math.floor((event.clientY - top) / scale))), width: frame.width, height: frame.height, originX: frame.originX ?? 0, originY: frame.originY ?? 0 }
  }
  const pointer = (event: PointerEvent<HTMLDivElement>) => {
    const now = performance.now()
    if (now - lastPointerSent.current < 35) return
    const point = mapPoint(event)
    if (point) { lastPointerSent.current = now; props.onInput({ type: 'move', ...point }) }
  }
  const click = (event: MouseEvent<HTMLDivElement>, button: 'left' | 'right' | 'middle') => {
    event.preventDefault()
    event.currentTarget.focus()
    const point = mapPoint(event)
    if (point) props.onInput({ type: 'click', ...point, button })
  }
  const keyboard = (event: KeyboardEvent<HTMLDivElement>) => {
    event.preventDefault()
    const keyCode = event.keyCode || event.which
    if (keyCode > 0 && keyCode <= 255 && !pressedKeys.current.has(keyCode)) { pressedKeys.current.add(keyCode); props.onInput({ type: 'key-down', keyCode }) }
  }
  const releaseKey = (keyCode: number) => { if (pressedKeys.current.delete(keyCode)) props.onInput({ type: 'key-up', keyCode }) }
  const releaseKeys = () => { for (const keyCode of pressedKeys.current) props.onInput({ type: 'key-up', keyCode }); pressedKeys.current.clear() }
  const wheel = (event: WheelEvent<HTMLDivElement>) => { event.preventDefault(); props.onInput({ type: 'scroll', delta: Math.max(-1200, Math.min(1200, Math.round(-event.deltaY))) }) }

  useEffect(() => {
    window.addEventListener('blur', releaseKeys)
    return () => { window.removeEventListener('blur', releaseKeys); releaseKeys() }
  }, [])

  const running = Boolean(state?.desktopHost.running)
  const effectivePassword = state?.desktopHost.controlPassword || ''

  return <>
    <section className="page-title-row"><div><div className="eyebrow"><span className="eyebrow-line" />ONE-CLICK REMOTE CONTROL</div><h1>远程控制</h1><p className="page-lead">输入对方的设备码和控制密码，直接连接 Windows 桌面。不需要手动配置端口。</p></div></section>

    <section className="desktop-quick-card">
      <div className="desktop-quick-icon"><Icon name="monitor" size={24} /></div>
      <div className="desktop-quick-copy"><h2>本机设备</h2><p>把下面两项发给可信的人，对方即可请求控制本机。</p><div className="credential-grid"><button type="button" className="credential-item" onClick={() => void copyCredential('device', state?.desktopHost.deviceCode ?? '')}><span>设备码</span><strong>{state?.desktopHost.deviceCode || '启动服务后生成'}</strong><small>{copied === 'device' ? '已复制' : '复制'}</small></button><button type="button" className="credential-item" onClick={() => void copyCredential('password', effectivePassword)}><span>控制密码</span><strong>{effectivePassword ? (showPassword ? effectivePassword : '••••••••••••') : '启动服务后生成'}</strong><small>{copied === 'password' ? '已复制' : showPassword ? '隐藏' : '显示'}</small></button></div>{effectivePassword && <button type="button" className="credential-reveal" onClick={() => setShowPassword(value => !value)}>{showPassword ? '隐藏控制密码' : '显示控制密码'}</button>}</div>
      {hostStarting ? <button className="secondary-button danger" onClick={props.onCancelHostStart}>取消启动</button> : <button className={running ? 'secondary-button danger' : 'primary-button'} disabled={busy} onClick={props.onToggleHost}>{running ? '停止本机服务' : '开启本机服务'}</button>}
    </section>

    {running && <section className="desktop-sharing-card"><div><span className="status-orb online" /><strong>本机已在线</strong><p>设备码和控制密码已通过 DPAPI 保护保存在本机。连接请求会直接验证这两项凭证。</p></div><button className="secondary-button" disabled={busy} onClick={props.onRotatePassword}>生成新密码</button></section>}

    <section className="desktop-viewer-card"><div className="section-heading"><div><h3>{viewer?.running ? '正在控制' : '连接另一台电脑'}</h3><p>{viewer?.running ? '鼠标移动、键盘和滚轮会实时发送到受控端。' : '向对方索取设备码和控制密码即可开始。'}</p></div></div>
      {viewer?.running ? <div className="remote-screen-wrap"><div className="remote-screen-toolbar"><span><i className="status-orb online" />已连接 · {viewer.peerName}</span><span>{frame ? `${frame.width} × ${frame.height}` : '等待画面'}</span><button className="secondary-button danger" onClick={props.onStopViewer}>结束控制</button></div><div className="remote-screen" tabIndex={0} role="application" aria-label="远程桌面画面" onPointerMove={pointer} onClick={event => click(event, 'left')} onAuxClick={event => click(event, 'middle')} onContextMenu={event => click(event, 'right')} onKeyDown={keyboard} onKeyUp={event => { event.preventDefault(); releaseKey(event.keyCode || event.which) }} onBlur={releaseKeys} onWheel={wheel}>{frame ? <img draggable={false} src={`data:image/jpeg;base64,${frame.frame}`} alt="远程桌面" /> : <div className="remote-screen-wait">正在接收画面…</div>}</div><p className="desktop-session-help">点击画面聚焦后控制鼠标和键盘；失焦时会自动释放按键。</p></div> : <form className="desktop-connect-form" onSubmit={event => { event.preventDefault(); props.onStartViewer() }}><label className="field-label" htmlFor="remote-device-code">对方设备码</label><input id="remote-device-code" className="field-input" value={deviceCode} onChange={event => props.onDeviceCode(event.target.value.toLowerCase().replace(/[^a-z0-9-]/g, '').slice(0, 31))} placeholder="例如 baka-a1b2c3d4e5f6a7b8" autoComplete="off"/><label className="field-label" htmlFor="remote-control-password">控制密码</label><input id="remote-control-password" className="field-input" type="password" value={password} onChange={event => props.onPassword(event.target.value)} placeholder="输入对方分享的控制密码" autoComplete="off"/>{notice && <div className="transfer-message">{notice}</div>}<div className="desktop-consent-note"><Icon name="shield" size={16} />连接使用 OpenP2P 加密通道；受控端会验证设备码和密码。</div><div className="desktop-connect-actions"><button type="submit" className="primary-button" disabled={busy || deviceCode.length < 8 || password.length < 12}>{busy ? '正在连接…' : '开始远程控制'}<span>→</span></button>{busy && <button type="button" className="secondary-button danger" onClick={props.onCancelViewer}>取消连接</button>}</div></form>}
    </section>
  </>
}
