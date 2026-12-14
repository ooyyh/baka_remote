import { useEffect, useRef } from 'react'
import type { KeyboardEvent, MouseEvent, PointerEvent, WheelEvent } from 'react'
import type { main } from '../wailsjs/go/models'
import './DesktopPage.css'

export type DesktopPairRequest = main.DesktopPending
export type DesktopFrame = { frame: string; width: number; height: number; originX?: number; originY?: number; peerName: string }
function Icon({name,size=18}:{name:string;size?:number}) { const paths:Record<string,string>={monitor:'M4 4h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-6v2h3v2H7v-2h3v-2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm0 2v10h16V6H4Z',shield:'M12 2 4 5v6c0 5.2 3.4 9.2 8 11 4.6-1.8 8-5.8 8-11V5l-8-3Z'}; return <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={paths[name]||paths.monitor}/></svg> }

export interface DesktopPageProps {
  state: main.AppState | null
  peers: main.Peer[]
  pairRequests: DesktopPairRequest[]
  dismissedPairIDs: ReadonlySet<string>
  viewer: main.DesktopViewerState | null
  frame: DesktopFrame | null
  code: string
  notice: string
  busy: boolean
  hostStarting: boolean
  onCode(value: string): void
  peerId: string
  onToggleHost(): void
  onCancelHostStart(): void
  onRenewCode(): void
  onApprove(request: DesktopPairRequest, approved: boolean): void
  onSelectPeer(peerId: string): void
  onAddPeer(): void
  onStartViewer(): void
  onCancelViewer(): void
  onStopViewer(): void
  onInput(input: main.DesktopInput): void
}

export default function DesktopPage(props: DesktopPageProps) {
  const { state, peers, pairRequests, viewer, frame, code, notice, busy, peerId } = props
  const pressedKeys = useRef(new Set<number>())
  const lastPointerSent = useRef(Number.NEGATIVE_INFINITY)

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
    return {
      x: Math.max(0, Math.min(frame.width - 1, Math.floor((event.clientX - left) / scale))),
      y: Math.max(0, Math.min(frame.height - 1, Math.floor((event.clientY - top) / scale))),
      width: frame.width,
      height: frame.height,
      originX: frame.originX ?? 0,
      originY: frame.originY ?? 0,
    }
  }

  const pointer = (event: PointerEvent<HTMLDivElement>) => {
    const now = performance.now()
    if (now - lastPointerSent.current < 45) return
    const point = mapPoint(event)
    if (point) {
      lastPointerSent.current = now
      props.onInput({ type: 'move', ...point })
    }
  }
  const click = (event: MouseEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.currentTarget.focus()
    const point = mapPoint(event)
    if (point) props.onInput({ type: 'click', ...point, button: 'left' })
  }
  const auxiliaryClick = (event: MouseEvent<HTMLDivElement>) => {
    if (event.button !== 1) return
    event.preventDefault()
    const point = mapPoint(event)
    if (point) props.onInput({ type: 'click', ...point, button: 'middle' })
  }
  const context = (event: MouseEvent<HTMLDivElement>) => {
    if (event.button !== 2) return
    event.preventDefault()
    event.currentTarget.focus()
    event.currentTarget.focus()
    const point = mapPoint(event)
    if (point) props.onInput({ type: 'click', ...point, button: 'right' })
  }
  const keyboard = (event: KeyboardEvent<HTMLDivElement>) => {
    event.preventDefault()
    const keyCode = event.keyCode || event.which
    if (keyCode > 0 && keyCode <= 255 && !pressedKeys.current.has(keyCode)) {
      pressedKeys.current.add(keyCode)
      props.onInput({ type: 'key-down', keyCode })
    }
  }
  const releaseKey = (keyCode: number) => {
    if (!pressedKeys.current.delete(keyCode)) return
    props.onInput({ type: 'key-up', keyCode })
  }
  const releaseKeys = () => {
    for (const keyCode of pressedKeys.current) props.onInput({ type: 'key-up', keyCode })
    pressedKeys.current.clear()
  }
  const keyUp = (event: KeyboardEvent<HTMLDivElement>) => {
    event.preventDefault()
    releaseKey(event.keyCode || event.which)
  }
  const wheel = (event: WheelEvent<HTMLDivElement>) => {
    event.preventDefault()
    props.onInput({ type: 'scroll', delta: Math.max(-1200, Math.min(1200, Math.round(-event.deltaY))) })
  }

  const desktopPeers = peers.filter(peer => peer.protocol === 'tcp' && peer.port === 32189 && (peer.host === '127.0.0.1' || peer.host === 'localhost'))
  const pairCode = state?.desktopHost.accessCode ?? ''
  const pending = [...new Map([...(state?.desktopHost.pending ?? []).filter(request => Date.now() - Date.parse(request.createdAt) < 60_000 && !props.dismissedPairIDs.has(request.id)), ...pairRequests.filter(request => Date.now() - Date.parse(request.createdAt) < 60_000)].map(request => [request.id, request])).values()]

  useEffect(() => {
    window.addEventListener('blur', releaseKeys)
    return () => {
      window.removeEventListener('blur', releaseKeys)
      releaseKeys()
    }
  }, [])

  return <>
    <section className="page-title-row"><div><div className="eyebrow"><span className="eyebrow-line"/>CONSENT-BASED DESKTOP</div><h1>内置远程桌面</h1><p className="page-lead">受控端每次明确批准后，屏幕帧与键鼠事件才会通过 OpenP2P 回环隧道传输。</p></div></section>
    <section className="desktop-host-card">
      <div className="desktop-host-icon"><Icon name="shield" size={22}/></div>
      <div className="desktop-host-main"><h3>本机受控服务</h3><p>本机服务只监听 127.0.0.1:32189；开启后把设备映射到该端口。配对码有效 5 分钟，批准前不会发送屏幕帧。</p>
        {state?.desktopHost.running && <div className="desktop-pair-code-wrap"><div className="desktop-pair-code">{pairCode || '已使用或过期'}<small>临时配对码 · 仅分享给可信控制端 · {state.desktopHost.codeExpires}</small></div><button className="secondary-button compact" disabled={busy || props.hostStarting || pending.length > 0} onClick={props.onRenewCode}>刷新配对码</button></div>}
      </div>
      {props.hostStarting ? <button className="secondary-button danger" onClick={props.onCancelHostStart}>取消启动</button> : <button className={state?.desktopHost.running ? 'secondary-button danger' : 'primary-button'} disabled={busy || (!state?.desktopHost.running && (!state?.hasToken || !state?.openP2pInstalled))} onClick={props.onToggleHost}>{state?.desktopHost.running ? '关闭受控服务' : '开启受控服务'}</button>}
        </section>
    {pending.length > 0 && <section className="pair-request-list" aria-live="assertive"><h3>等待本机批准</h3>{pending.map(request => <div className="pair-request-row" key={request.id}><div><strong>远程桌面控制请求</strong><span>转发连接地址 {request.remote} · {new Date(request.createdAt).toLocaleTimeString()}</span></div><button className="secondary-button danger" onClick={() => props.onApprove(request, false)}>拒绝</button><button className="primary-button" onClick={() => props.onApprove(request, true)}>批准一次</button></div>)}</section>}
    <section className="desktop-viewer-card"><div className="section-heading"><div><h3>连接受控桌面</h3><p>控制端设备需配置 TCP/32189 → 远端 127.0.0.1:32189 映射。</p></div>{!viewer?.running && <button className="secondary-button" onClick={props.onAddPeer}>添加桌面设备</button>}</div>
         {viewer?.running ? <div className="remote-screen-wrap"><div className="remote-screen-toolbar"><span><i className="status-orb online"/>已连接 · {viewer.peerName}</span><span>{frame ? `${frame.width} × ${frame.height}` : '等待首帧'}</span><button className="secondary-button danger" onClick={props.onStopViewer}>结束控制</button></div><div className="remote-screen" tabIndex={0} role="application" aria-label="远程桌面画面，点击后发送键盘输入" onPointerMove={pointer} onClick={click} onAuxClick={auxiliaryClick} onContextMenu={context} onKeyDown={keyboard} onKeyUp={keyUp} onBlur={releaseKeys} onWheel={wheel}>{frame ? <img draggable={false} src={`data:image/jpeg;base64,${frame.frame}`} alt="远程受控屏幕"/> : <div className="remote-screen-wait">正在等待屏幕画面…</div>}</div><p className="desktop-session-help">点击画面聚焦后发送键盘按键；支持鼠标移动、左键、右键、中键和滚轮。失焦或结束会话时会释放按键。</p></div> : <div className="desktop-connect-form"><label className="field-label" htmlFor="desktop-peer">受控端设备</label><select id="desktop-peer" className="field-input" value={peerId} onChange={event => props.onSelectPeer(event.target.value)}><option value="">选择 TCP/32189 内置桌面设备…</option>{desktopPeers.map(peer => <option key={peer.id} value={peer.id}>{peer.name} · {peer.nodeName}</option>)}</select>{desktopPeers.length === 0 && <span className="field-help">请先添加设备：服务选择「Baka 内置桌面 TCP/32189」，目标主机填 127.0.0.1，本地端口选一个空闲端口。</span>}<label className="field-label" htmlFor="desktop-code">受控端屏幕显示的配对码</label><input id="desktop-code" className="field-input" inputMode="numeric" maxLength={8} value={code} onChange={event => props.onCode(event.target.value.replace(/\D/g,'').slice(0,8))} placeholder="8 位数字 · 通过可信渠道取得"/>{notice && <div className="transfer-message">{notice}</div>}<div className="desktop-consent-note"><Icon name="shield" size={16}/>隧道建立后会通知对端；只有本机批准后才会收到屏幕画面。</div>{busy ? <button className="secondary-button danger" onClick={props.onCancelViewer}>取消连接请求</button> : <button className="primary-button" disabled={!peerId || code.length !== 8} onClick={props.onStartViewer}>申请远程桌面控制<Icon name="arrow" size={15}/></button>}</div>}
    </section>
  </>
}
