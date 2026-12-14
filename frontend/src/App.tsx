import { useEffect, useMemo, useRef, useState } from 'react'
import './App.css'
import { AddDevice, ApproveDesktopPairing, CancelDesktopHostStart, CancelDesktopViewerStart, CancelTransfer, Connect, DeletePeer, DesktopViewerCommand, Disconnect, GetState, InstallOpenP2P, OpenRDP, PickOpenP2P, PickTransferFile, PickTransferSavePath, RenewDesktopPairingCode, SaveSettings, StartDesktopHost, StartDesktopViewer, StartHost, StopDesktopHost, StopDesktopViewer, StopHost, TransferFile } from '../wailsjs/go/main/App'
import type { main } from '../wailsjs/go/models'
import { EventsOn } from '../wailsjs/runtime/runtime'
import DesktopPage, { type DesktopFrame, type DesktopPairRequest } from './DesktopPage'

type Page = 'home' | 'devices' | 'desktop' | 'files' | 'sessions' | 'settings'
type DeviceForm = { name: string; nodeName: string; protocol: string; host: string; port: number; localPort: number }
type SettingsForm = Pick<main.Settings, 'nodeName' | 'token' | 'openP2pPath' | 'startOnBoot' | 'peers'>
type TransferPayload = { peerId: string; direction: 'upload' | 'download'; username: string; password: string; localPath: string; remotePath: string; trustedFingerprint: string }

const iconPaths: Record<string, string> = {
  logo: 'M12 2 3.8 6.5v11L12 22l8.2-4.5v-11L12 2Zm0 2.1 6.2 3.4v7.2L12 18l-6.2-3.3V7.5L12 4.1Zm0 3-3.5 2v4l3.5 1.9 3.5-1.9v-4L12 7.1Z',
  home: 'M3 10.8 12 3l9 7.8v9.7a.5.5 0 0 1-.5.5h-5.8v-6.3H9.3V21H3.5a.5.5 0 0 1-.5-.5v-9.7Z',
  devices: 'M4 4h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-6v2h3v2H7v-2h3v-2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm0 2v10h16V6H4Z',
  file: 'M6 2h8l5 5v15H6a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2Zm7 2v4h4l-4-4Zm-5 8h8v1.7H8V12Zm0 4h8v1.7H8V16Z',
  history: 'M12 3a9 9 0 1 1-8.5 12h2.2A6.8 6.8 0 1 0 6 8L9 11H2V4l2.4 2.4A8.9 8.9 0 0 1 12 3Zm-1 4h2v4.6l3.4 2-1 1.7-4.4-2.6V7Z',
  settings: 'M19.4 13a7.8 7.8 0 0 0 0-2l2-1.5-2-3.5-2.4 1a7.3 7.3 0 0 0-1.7-1L15 3h-4l-.4 3a7.3 7.3 0 0 0-1.7 1l-2.4-1-2 3.5 2 1.5a7.8 7.8 0 0 0 0 2l-2 1.5 2 3.5 2.4-1a7.3 7.3 0 0 0 1.7 1l.4 3h4l.4-3a7.3 7.3 0 0 0 1.7-1l2.4 1 2-3.5-2-1.5ZM13 15.5a3.5 3.5 0 1 1 0-7 3.5 3.5 0 0 1 0 7Z',
  plus: 'M11 4h2v7h7v2h-7v7h-2v-7H4v-2h7V4Z',
  search: 'M10.5 3a7.5 7.5 0 1 0 4.7 13.3L20 21l1.4-1.4-4.8-4.8A7.5 7.5 0 0 0 10.5 3Zm0 2a5.5 5.5 0 1 1 0 11 5.5 5.5 0 0 1 0-11Z',
  monitor: 'M4 4h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-6v2h3v2H7v-2h3v-2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Zm0 2v10h16V6H4Z',
  arrow: 'M5 12h13l-5-5 1.4-1.4L22 13l-7.6 7.4L13 19l5-5H5v-2Z',
  copy: 'M8 3h11a2 2 0 0 1 2 2v13h-2V5H8V3ZM5 7h11a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2Zm0 2v10h11V9H5Z',
  close: 'm6 5-1 1 6 6-6 6 1 1 6-6 6 6 1-1-6-6 6-6-1-1-6 6-6-6Z',
  shield: 'M12 2 4 5v6c0 5.2 3.4 9.2 8 11 4.6-1.8 8-5.8 8-11V5l-8-3Zm0 2.2 6 2.2V11c0 4.1-2.4 7.4-6 9-3.6-1.6-6-4.9-6-9V6.4l6-2.2Zm-1 3.3v5.2l-2-2-1.4 1.4L11 16l5-5-1.4-1.4-2.6 2.6V7.5h-2Z',
  dots: 'M5 12a2 2 0 1 0 0 .1V12Zm7-2a2 2 0 1 0 0 4 2 2 0 0 0 0-4Zm7 0a2 2 0 1 0 0 4 2 2 0 0 0 0-4Z',
  keyboard: 'M3 5h18a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H3a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2Zm0 2v10h18V7H3Zm2 2h2v2H5V9Zm4 0h2v2H9V9Zm4 0h2v2h-2V9Zm4 0h2v2h-2V9ZM5 13h2v2H5v-2Zm4 0h6v2H9v-2Zm8 0h2v2h-2v-2Z',
  refresh: 'M12 4a8 8 0 0 1 7.7 5.8h-2.1A6 6 0 0 0 7 7l2.1 2.1H3V3l2.5 2.5A8 8 0 0 1 12 4Zm1 5v4.4l3.1 1.8-1 1.7-4.1-2.4V9h2Zm6 4h2a9 9 0 0 1-15.5 4.5L4 21v-6h6l-2 2a6.9 6.9 0 0 0 11-4Z',
}

function Icon({ name, size = 18 }: { name: string; size?: number }) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={iconPaths[name] ?? iconPaths.monitor} /></svg>
}

function App() {
  const [page, setPage] = useState<Page>('home')
  const [state, setState] = useState<main.AppState | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [query, setQuery] = useState('')
  const [modal, setModal] = useState<'add' | 'settings' | null>(null)
  const [draft, setDraft] = useState<SettingsForm>({ nodeName: '', token: '', openP2pPath: '', startOnBoot: false, peers: [] })
  const draftInitialized = useRef(false)
  const startupNoticeShown = useRef(false)
  const [device, setDevice] = useState<DeviceForm>({ name: '', nodeName: '', protocol: 'tcp', host: '127.0.0.1', port: 3389, localPort: 13389 })
  const [transferPeerID, setTransferPeerID] = useState('')
  const [transferDirection, setTransferDirection] = useState<'upload'|'download'>('upload')
  const [transferUsername, setTransferUsername] = useState('')
  const [transferPassword, setTransferPassword] = useState('')
  const [transferLocalPath, setTransferLocalPath] = useState('')
  const [transferRemotePath, setTransferRemotePath] = useState('')
  const [transferFingerprint, setTransferFingerprint] = useState('')
  const [transferFingerprintPeerID, setTransferFingerprintPeerID] = useState('')
  const [transferMessage, setTransferMessage] = useState('')
  const [pairRequests, setPairRequests] = useState<DesktopPairRequest[]>([])
  const dismissedPairIDs = useRef(new Set<string>())
  const [desktopFrame, setDesktopFrame] = useState<DesktopFrame | null>(null)
  const desktopInputQueue = useRef<Promise<void>>(Promise.resolve())
  const [desktopViewer, setDesktopViewer] = useState<main.DesktopViewerState | null>(null)
  const [desktopPeerID, setDesktopPeerID] = useState('')
  const [desktopPairCode, setDesktopPairCode] = useState('')
  const [desktopNotice, setDesktopNotice] = useState('')
  const [desktopHostStarting, setDesktopHostStarting] = useState(false)
  const [desktopViewerStarting, setDesktopViewerStarting] = useState(false)

  const refresh = async () => {
    try {
      const next = await GetState()
      setState(next)
      const pendingPairIDs = new Set((next.desktopHost?.pending ?? []).map(request => request.id))
      for (const id of dismissedPairIDs.current) if (!pendingPairIDs.has(id)) dismissedPairIDs.current.delete(id)
      if (next.startupNotice && !startupNoticeShown.current) {
        startupNoticeShown.current = true
        showNotice(next.startupNotice)
      }
      if (!draftInitialized.current) {
        setDraft({ ...next.settings, token: '' })
        draftInitialized.current = true
      }
    } catch (error) { showNotice(String(error)) }
    finally { setLoading(false) }
  }

  useEffect(() => { void refresh() }, [])
  useEffect(() => {
    const offPair = EventsOn('desktop:pair-request', (request: DesktopPairRequest) => {
      dismissedPairIDs.current.delete(request.id)
      setPairRequests(current => [...current.filter(item => item.id !== request.id), request])
      setDesktopNotice(`收到来自 ${request.remote} 的桌面控制请求，请审核后再批准。`)
      setPage('desktop')
    })
    const offPairResolved = EventsOn('desktop:pair-resolved', (id: string) => { dismissedPairIDs.current.add(id); setPairRequests(current => current.filter(item => item.id !== id)) })
    const offFrame = EventsOn('desktop:frame', (frame: DesktopFrame) => setDesktopFrame(frame))
    const offDisconnected = EventsOn('desktop:disconnected', (reason: string) => { setDesktopViewer(null); setDesktopFrame(null); setDesktopNotice(reason) })
    const offHostDisconnected = EventsOn('desktop:host-disconnected', (reason: string) => { dismissedPairIDs.current.clear(); setPairRequests([]); setDesktopHostStarting(false); setDesktopNotice(reason); void refresh() })
    return () => { offPair(); offPairResolved(); offFrame(); offDisconnected(); offHostDisconnected() }
  }, [])
  useEffect(() => {
    const id = window.setInterval(() => { void refresh() }, 2800)
    return () => window.clearInterval(id)
  }, [])

  const showNotice = (message: string) => {
    setNotice(message)
    window.setTimeout(() => setNotice(''), 4200)
  }

  const peerList = state?.settings.peers ?? []
  const filteredPeers = useMemo(() => peerList.filter(peer => `${peer.name} ${peer.nodeName} ${peer.protocol}`.toLowerCase().includes(query.toLowerCase())), [peerList, query])
  const activeTunnel = state?.tunnel?.running ? state.tunnel : state?.host?.running ? state.host : null
  const localHostActive = Boolean(state?.host?.running && !state?.tunnel?.running)

  const run = async (operation: () => Promise<unknown>, success: string) => {
    setBusy(true)
    try { await operation(); await refresh(); showNotice(success) }
    catch (error) { showNotice(error instanceof Error ? error.message : String(error)) }
    finally { setBusy(false) }
  }

  const saveSettings = async () => {
    await run(async () => { await SaveSettings(draft as main.Settings); setDraft(prev => ({ ...prev, token: '' })); setModal(null) }, '设置已保存')
  }

  const installOpenP2P = async () => {
    await run(async () => { const next = await InstallOpenP2P(); setDraft(prev => ({ ...prev, ...next.settings, token: prev.token })) }, 'OpenP2P 客户端已安装')
  }

  const pickOpenP2P = async () => {
    try {
      const path = await PickOpenP2P()
      if (path) setDraft(prev => ({ ...prev, openP2pPath: path }))
    } catch (error) { showNotice(String(error)) }
  }

  const connect = async (peer: main.Peer) => {
    const request: main.ConnectRequest = { peerNode: peer.nodeName, protocol: peer.protocol, targetHost: peer.host, targetPort: peer.port, localPort: peer.localPort }
    await run(async () => { await Connect(request); setPage('home') }, `已建立到 ${peer.name} 的 P2P 隧道`)
  }

  const chooseTransferFile = async () => {
    try { const path = await PickTransferFile(); if (path) setTransferLocalPath(path) }
    catch (error) { showNotice(String(error)) }
  }

  const chooseTransferSavePath = async () => {
    try { const path = await PickTransferSavePath(transferRemotePath); if (path) setTransferLocalPath(path) }
    catch (error) { showNotice(String(error)) }
  }

  const transferFile = async () => {
    setBusy(true); setTransferMessage('正在建立 OpenP2P 隧道并验证 SSH 主机密钥…')
    try {
      const request = { peerId: transferPeerID, direction: transferDirection, username: transferUsername, password: transferPassword, localPath: transferLocalPath, remotePath: transferRemotePath, trustedFingerprint: transferFingerprintPeerID === transferPeerID ? transferFingerprint : '' } as Parameters<typeof TransferFile>[0]
      const result = await TransferFile(request)
      setTransferPassword('')
      setTransferMessage(`${result.direction === 'upload' ? '上传完成' : '下载完成'} · ${result.fileName} · ${(result.bytes / 1024 / 1024).toFixed(2)} MB`)
      showNotice('SFTP 文件传输完成')
    } catch (error) {
      setTransferPassword('')
      setTransferMessage(error instanceof Error ? error.message : String(error))
    } finally { setBusy(false); await refresh() }
  }

  const approveDesktop = async (request: DesktopPairRequest, approved: boolean) => {
    try { await ApproveDesktopPairing(request.id, approved); setPairRequests(items => items.filter(item => item.id !== request.id)); showNotice(approved ? '已批准一次桌面会话' : '已拒绝桌面请求'); window.setTimeout(() => { void refresh() }, 700) }
    catch (error) { showNotice(String(error)) }
  }
  const toggleDesktopHost = async () => {
    const starting = !state?.desktopHost.running
    if (starting) setDesktopHostStarting(true)
    try { if (state?.desktopHost.running) { await StopDesktopHost(); setPairRequests([]) } else await StartDesktopHost(); await refresh() }
    catch (error) { const message = error instanceof Error ? error.message : String(error); if (!message.toLowerCase().includes('cancel')) showNotice(message) }
    finally { setDesktopHostStarting(false) }
  }
  const startDesktopViewer = async () => {
    if (!desktopPeerID || desktopPairCode.length !== 8) return
    setDesktopViewerStarting(true); setDesktopNotice('正在建立 OpenP2P 隧道并等待受控端批准…')
    try { const result=await StartDesktopViewer(desktopPeerID,desktopPairCode);setDesktopViewer(result);setDesktopFrame(null);setDesktopNotice('受控端已批准，正在接收屏幕帧…') }
    catch (error) { setDesktopNotice(error instanceof Error ? error.message : String(error)) }
    finally { setDesktopViewerStarting(false);setDesktopPairCode('');await refresh() }
  }
  const stopDesktopViewer = async () => { try { await StopDesktopViewer();setDesktopViewer(null);setDesktopFrame(null);setDesktopNotice('桌面会话已结束') } catch(error){showNotice(String(error))} finally{await refresh()} }
  const sendDesktopInput = (input: main.DesktopInput) => {
    desktopInputQueue.current = desktopInputQueue.current.then(() => DesktopViewerCommand(input)).catch(error => { setDesktopNotice(String(error)) })
  }
  const addPeer = async () => {
    const input = { id: '', ...device } as main.Peer
    await run(async () => { const next = await AddDevice(input); if (input.port === 32189) { const saved = next.settings.peers.find(peer => peer.nodeName === input.nodeName && peer.port === 32189); if (saved) setDesktopPeerID(saved.id); setPage('desktop') }; setModal(null); setDevice({ name: '', nodeName: '', protocol: 'tcp', host: '127.0.0.1', port: 3389, localPort: 13389 }) }, '设备已添加')
  }

  const nav = [
    { id: 'home' as const, title: '概览', icon: 'home' },
    { id: 'devices' as const, title: '设备管理', icon: 'devices', count: peerList.length },
    { id: 'desktop' as const, title: '远程桌面', icon: 'monitor' },
    { id: 'files' as const, title: '文件传输', icon: 'file' },
    { id: 'sessions' as const, title: '连接记录', icon: 'history', soon: true },
  ]

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand-lockup"><div className="brand-mark"><Icon name="logo" size={24} /></div><div><div className="brand-title">baka<span>remote</span></div><div className="brand-caption">REMOTE SUPPORT</div></div></div>
        <div className="workspace-label">工作台</div>
        <nav className="side-nav" aria-label="主导航">
          {nav.map(item => <button key={item.id} className={`nav-item ${page === item.id ? 'active' : ''}`} onClick={() => item.soon ? showNotice('该模块正在规划中') : setPage(item.id)}><Icon name={item.icon} /><span>{item.title}</span>{item.count ? <span className="nav-count">{item.count}</span> : null}{item.soon ? <span className="soon-tag">SOON</span> : null}</button>)}
        </nav>
        <div className="sidebar-spacer" />
        <div className="network-card"><div className="network-head"><span className={`status-orb ${state?.openP2pInstalled ? 'online' : ''}`} /><span>连接网络</span><span className="network-status">{state?.openP2pInstalled ? '就绪' : '未配置'}</span></div><p>{state?.openP2pInstalled ? `OpenP2P ${state.openP2pVersion}` : '配置 P2P 网络，开始远程协助'}</p><button className="network-action" onClick={() => setModal('settings')}>{state?.openP2pInstalled ? '管理网络设置' : '立即配置'}<Icon name="arrow" size={15} /></button></div>
        <button className={`nav-item settings-link ${page === 'settings' ? 'active' : ''}`} onClick={() => { setPage('settings'); setModal('settings') }}><Icon name="settings" /><span>设置</span></button>
        <div className="sidebar-account"><div className="account-avatar">B</div><div className="account-meta"><strong>本机设备</strong><span>{state?.settings.nodeName || '正在识别…'}</span></div><button className="icon-button quiet" aria-label="打开设置" onClick={() => setModal('settings')}><Icon name="dots" /></button></div>
      </aside>

      <main className="main-area">
        <header className="topbar"><div className="breadcrumbs"><span>工作台</span><span className="crumb-divider">/</span><strong>{page === 'home' ? '概览' : page === 'devices' ? '设备管理' : page === 'desktop' ? '远程桌面' : page === 'settings' ? '设置' : page === 'files' ? '文件传输' : '连接记录'}</strong></div><div className="topbar-right"><span className="encryption-label"><Icon name="shield" size={15} />端到端加密通道</span><span className="topbar-divider" /><button className="icon-button" aria-label="刷新" onClick={() => void refresh()}><Icon name="refresh" /></button><div className="account-avatar small">B</div></div></header>
        <div className="content-scroll"><div className="page-content">
          {page === 'home' && <>
            <section className="welcome-row"><div><div className="eyebrow"><span className="eyebrow-line" />REMOTE WORKSPACE</div><h1>远程协作，<span>轻松开始。</span></h1><p className="page-lead">安全连接你的设备与团队，让每一次远程协助都简单直观。</p></div><button className="primary-button" onClick={() => { setDevice({ name: '', nodeName: '', protocol: 'tcp', host: '127.0.0.1', port: 3389, localPort: 13389 }); setModal('add') }}><Icon name="plus" />添加设备</button></section>

            <section className="hero-card"><div className="hero-grid" /><div className="hero-copy"><div className="hero-kicker"><span className="live-dot" />REMOTE CONNECTION</div><h2>{localHostActive ? (activeTunnel?.connected ? '本机节点已就绪' : '本机节点正在连接…') : activeTunnel ? (activeTunnel.connected ? '远程通道已建立' : '正在建立远程连接…') : '准备好开始远程连接了吗？'}</h2><p>{activeTunnel ? (activeTunnel.connected ? `${activeTunnel.peerNode} · ${activeTunnel.localAddress || 'P2P 节点运行中'}` : (activeTunnel.log?.split('\n').slice(-1)[0] || `正在连接 ${activeTunnel.peerNode}，等待 OpenP2P 隧道就绪…`)) : '连接你已授权的远程设备，安全、快速地开展协作。'}</p>{activeTunnel ? <div className="hero-actions"><span className="connected-chip"><span className={`status-orb ${activeTunnel.connected ? 'online' : ''}`} />{activeTunnel.connected ? (localHostActive ? '本机节点在线' : '连接运行中') : '正在拨号'}</span><button className="hero-secondary" onClick={() => void run(() => localHostActive ? StopHost() : Disconnect(), localHostActive ? '本机节点已停止' : '连接已断开')}>{localHostActive ? '停止本机节点' : '断开连接'}</button>{!localHostActive && state?.tunnel?.running && state.tunnel.connected && state.tunnel.protocol === 'tcp' && state.tunnel.targetAddress.endsWith(':3389') && state.platform === 'windows' && <button className="hero-launch" onClick={() => void run(() => OpenRDP(), '已启动远程桌面')}>打开远程桌面 <Icon name="arrow" size={15} /></button>}</div> : <button className="hero-cta" onClick={() => setPage('devices')}>选择一台设备<Icon name="arrow" size={16} /></button>}</div><div className="hero-visual" aria-hidden="true"><div className="orbit orbit-one"/><div className="orbit orbit-two"/><div className="orbit orbit-three"/><div className="hero-device"><div className="device-top"><span/><span/><span/></div><div className="device-screen"><div className="screen-rail"/><div className="screen-content"><div className="screen-bar wide"/><div className="screen-bar"/><div className="screen-bars"><i/><i/><i/><i/><i/><i/><i/></div><div className="screen-line"/></div><div className="screen-side"><i/><i/><i/><i/></div></div></div><div className="float-card float-lock"><Icon name="shield" size={18}/><span>安全加密</span><b>●</b></div><div className="float-card float-speed"><span className="speed-wave">⌁</span><span>低延迟连接</span><b>12 ms</b></div><div className="visual-node node-left"/><div className="visual-node node-right"/></div></section>

            <section className="stats-grid"><div className="stat-card"><div className="stat-icon purple"><Icon name="devices" /></div><div className="stat-label">我的设备</div><div className="stat-bottom"><strong>{peerList.length.toString().padStart(2, '0')}</strong><span>台已保存</span></div><div className="stat-footnote">随时连接已配置的远端服务</div></div><div className="stat-card"><div className="stat-icon green"><Icon name="shield" /></div><div className="stat-label">网络状态</div><div className="stat-bottom"><strong className="state-word">{state?.openP2pInstalled ? '已就绪' : '待配置'}</strong><span className={`state-pill ${state?.openP2pInstalled ? 'good' : 'pending'}`}><i/>{state?.openP2pInstalled ? 'OpenP2P' : '尚未安装'}</span></div><div className="stat-footnote">{state?.hasToken ? '访问令牌已安全保存' : '配置访问令牌以加入网络'}</div></div><div className="stat-card"><div className="stat-icon blue"><Icon name="history" /></div><div className="stat-label">当前会话</div><div className="stat-bottom"><strong>{activeTunnel ? '01' : '00'}</strong><span>个活跃连接</span></div><div className="stat-footnote">{activeTunnel ? `已连接 ${activeTunnel.peerNode}` : '没有正在运行的远程会话'}</div></div></section>

            <section className="section-heading"><div><h3>最近设备</h3><p>快速访问你最近使用的远程设备</p></div><button className="text-button" onClick={() => setPage('devices')}>全部设备 <Icon name="arrow" size={15} /></button></section>
            <DeviceList peers={filteredPeers.slice(0, 3)} activeTunnel={state?.tunnel} onConnect={connect} onDelete={id => void run(() => DeletePeer(id), '设备已删除')} busy={busy} onAdd={() => setModal('add')} emptyText="还没有保存的设备。添加你的第一台远程设备，即可开始连接。" />
            {!state?.hasToken && <div className="setup-banner"><div className="setup-icon"><Icon name="shield" /></div><div><strong>配置 OpenP2P 网络</strong><p>填写 OpenP2P 控制台访问令牌后，即可使用设备互联与端口转发。</p></div><button onClick={() => setModal('settings')}>开始配置<Icon name="arrow" size={15}/></button></div>}
          </>}

          {page === 'desktop' && <DesktopPage state={state} peers={peerList} pairRequests={pairRequests} dismissedPairIDs={dismissedPairIDs.current} viewer={desktopViewer} frame={desktopFrame} code={desktopPairCode} notice={desktopNotice} busy={desktopViewerStarting} hostStarting={desktopHostStarting} peerId={desktopPeerID} onCode={setDesktopPairCode} onToggleHost={() => void toggleDesktopHost()} onCancelHostStart={() => void CancelDesktopHostStart()} onRenewCode={() => void RenewDesktopPairingCode().then(refresh).catch(error => showNotice(String(error)))} onApprove={approveDesktop} onSelectPeer={setDesktopPeerID} onAddPeer={() => { setDevice({ name: '受控电脑', nodeName: '', protocol: 'tcp', host: '127.0.0.1', port: 32189, localPort: 42189 }); setModal('add') }} onStartViewer={() => void startDesktopViewer()} onCancelViewer={() => void CancelDesktopViewerStart()} onStopViewer={() => void stopDesktopViewer()} onInput={sendDesktopInput} />}

          {page === 'devices' && <><section className="page-title-row"><div><div className="eyebrow"><span className="eyebrow-line" />YOUR WORKSPACE</div><h1>设备管理</h1><p className="page-lead">管理远端服务配置，快速发起安全的 P2P 连接。</p></div><button className="primary-button" onClick={() => setModal('add')}><Icon name="plus"/>添加设备</button></section><section className="device-toolbar"><div className="search-box"><Icon name="search" size={17}/><input aria-label="搜索设备" value={query} onChange={e => setQuery(e.target.value)} placeholder="搜索设备名称或节点…"/></div><span className="device-total">{peerList.length} 台设备</span></section><DeviceList peers={filteredPeers} activeTunnel={state?.tunnel} onConnect={connect} onDelete={id => void run(() => DeletePeer(id), '设备已删除')} busy={busy} onAdd={() => setModal('add')} emptyText={query ? '没有匹配的设备，请尝试其他搜索词。' : '还没有保存的设备。添加你的第一台远程设备，即可开始连接。'} /></>}

          {page === 'settings' && <><section className="page-title-row"><div><div className="eyebrow"><span className="eyebrow-line"/>PREFERENCES</div><h1>设置</h1><p className="page-lead">管理网络身份、OpenP2P 客户端与应用偏好。</p></div></section><div className="settings-page-card"><div className="settings-page-icon"><Icon name="shield" size={22}/></div><div className="settings-page-copy"><h3>OpenP2P 网络与隐私</h3><p>访问凭证加密存储于本机系统账户；本机节点默认不共享转发带宽。</p><div className="settings-page-summary"><span>本机节点</span><code>{state?.settings.nodeName}</code><span>客户端</span><code>{state?.openP2pInstalled ? `${state.openP2pVersion} · 已安装` : '尚未安装'}</code></div></div><button className="secondary-button" onClick={() => setModal('settings')}>编辑设置</button></div><div className="settings-page-card"><div className="settings-page-icon green"><Icon name="monitor" size={22}/></div><div className="settings-page-copy"><h3>本机受控服务</h3><p>启动本机 OpenP2P 节点，供控制台内已授权的设备访问本地服务。</p><div className="host-state"><span className={`status-orb ${state?.host?.running ? 'online' : ''}`}/>{state?.host?.running ? `在线 · 节点 ${state.host.peerNode}` : '当前未启动'}</div></div><button className={state?.host?.running ? 'secondary-button danger' : 'secondary-button'} onClick={() => void run(() => state?.host?.running ? StopHost() : StartHost(), state?.host?.running ? '本机节点已停止' : '本机节点已启动')}>{state?.host?.running ? '停止节点' : '启动本机节点'}</button></div><div className="settings-page-card"><div className="settings-page-icon blue"><Icon name="keyboard" size={22}/></div><div className="settings-page-copy"><h3>连接能力</h3><p>TCP / UDP 端口转发 · Windows 远程桌面快捷启动 · 设备清单本地保存</p></div></div></>}

          {page === 'files' && <><section className="page-title-row"><div><div className="eyebrow"><span className="eyebrow-line"/>SECURE FILE TRANSFER</div><h1>文件传输</h1><p className="page-lead">通过 OpenP2P SSH 隧道进行端到端加密的 SFTP 上传与下载。</p></div></section><section className="transfer-card"><div className="transfer-card-heading"><div className="transfer-icon"><Icon name="file" size={20}/></div><div><h3>新建 SFTP 传输</h3><p>密码仅用于当前会话；known_hosts 严格校验，首次连接须核验 SHA-256 指纹。</p></div></div><div className="modal-body transfer-form"><div><label className="field-label" htmlFor="transfer-device">SSH 设备（TCP/22）</label><select id="transfer-device" className="field-input" value={transferPeerID} onChange={e => { setTransferPeerID(e.target.value); setTransferFingerprint(''); setTransferFingerprintPeerID('') }}><option value="">选择已配置 SSH 的设备…</option>{peerList.filter(peer => peer.protocol === 'tcp' && peer.port === 22).map(peer => <option key={peer.id} value={peer.id}>{peer.name} · {peer.nodeName}</option>)}</select>{!peerList.some(peer => peer.protocol === 'tcp' && peer.port === 22) && <span className="field-help">还没有 SSH 设备？请添加设备，并选择 SSH (TCP 22) 服务。</span>}</div><div className="field-row"><div><label className="field-label" htmlFor="ssh-user">SSH 用户名</label><input id="ssh-user" className="field-input" autoComplete="username" value={transferUsername} onChange={e => setTransferUsername(e.target.value)} placeholder="远程系统用户名"/></div><div><label className="field-label" htmlFor="ssh-password">SSH 密码</label><input id="ssh-password" className="field-input" type="password" autoComplete="current-password" value={transferPassword} onChange={e => setTransferPassword(e.target.value)} placeholder="仅当前传输期间使用"/></div></div><div className="transfer-direction"><span>传输方向</span><div><button className={transferDirection === 'upload' ? 'selected' : ''} onClick={() => setTransferDirection('upload')}>上传至远程设备</button><button className={transferDirection === 'download' ? 'selected' : ''} onClick={() => setTransferDirection('download')}>下载到本机</button></div></div>{transferDirection === 'upload' ? <div><label className="field-label" htmlFor="local-upload">本地文件</label><div className="file-picker-row"><input id="local-upload" className="field-input" value={transferLocalPath} onChange={e => setTransferLocalPath(e.target.value)} placeholder="选择要上传的文件…"/><button className="secondary-button" onClick={() => void chooseTransferFile()}>浏览</button></div></div> : <div><label className="field-label" htmlFor="local-save">本机保存位置</label><div className="file-picker-row"><input id="local-save" className="field-input" value={transferLocalPath} onChange={e => setTransferLocalPath(e.target.value)} placeholder="选择下载保存路径…"/><button className="secondary-button" onClick={() => void chooseTransferSavePath()}>浏览</button></div></div>}<div><label className="field-label" htmlFor="remote-path">远程文件路径</label><input id="remote-path" className="field-input" value={transferRemotePath} onChange={e => setTransferRemotePath(e.target.value)} placeholder={transferDirection === 'upload' ? '/home/user/upload/file.ext' : '/home/user/download/file.ext'}/></div><div><label className="field-label" htmlFor="ssh-fingerprint">首次连接主机指纹确认（可选）</label><input id="ssh-fingerprint" className="field-input fingerprint-input" value={transferFingerprint} onChange={e => { setTransferFingerprint(e.target.value); setTransferFingerprintPeerID(transferPeerID) }} placeholder="SHA256:…（请先通过独立可信渠道核对）"/><span className="field-help">若 SSH 主机密钥未录入 known_hosts，首次连接会显示指纹；核对后粘贴完整指纹并重试。已有密钥发生变化时仍会直接阻断连接。</span></div>{transferMessage && <div className={`transfer-message ${transferMessage.includes('完成') ? 'success' : ''}`} role="status">{transferMessage}</div>}<div className="transfer-actions"><span><Icon name="shield" size={15}/>SSH 主机密钥验证 · 单文件上限 20 GiB</span>{busy && <button className="secondary-button" onClick={() => { CancelTransfer(); setTransferMessage('正在取消传输并清理临时隧道…') }}>取消传输</button>}<button className="primary-button" disabled={busy || !transferPeerID || !transferUsername || !transferPassword || !transferLocalPath || !transferRemotePath} onClick={() => void transferFile()}>{busy ? '正在安全传输…' : transferDirection === 'upload' ? '开始上传' : '开始下载'}<Icon name="arrow" size={15}/></button></div></div></section></>}
          {page === 'sessions' && <div className="placeholder-page"><div className="placeholder-icon"><Icon name="history" size={28}/></div><h2>连接记录</h2><p>会话历史与设备审计列表正在规划中。</p><button className="secondary-button" onClick={() => setPage('home')}>返回概览</button></div>}

          <footer className="page-footer"><span>BAKA REMOTE <i>·</i> 远程协作，由连接开始</span><span><Icon name="shield" size={13}/>连接凭证仅存储于本机</span></footer>
        </div></div>
      </main>

      {notice && <div role="status" className="toast"><span className="toast-mark">i</span>{notice}<button onClick={() => setNotice('')} aria-label="关闭通知"><Icon name="close" size={16}/></button></div>}
      {page !== 'desktop' && desktopHostStarting && <div className="desktop-pending-action" role="status"><span>正在等待 OpenP2P 节点就绪…</span><button className="secondary-button danger" onClick={() => void CancelDesktopHostStart()}>取消启动</button></div>}
      {page !== 'desktop' && desktopViewerStarting && <div className="desktop-pending-action" role="status"><span>{desktopNotice}</span><button className="secondary-button danger" onClick={() => void CancelDesktopViewerStart()}>取消桌面请求</button></div>}
      {modal === 'settings' && <div className="modal-backdrop" role="presentation" onMouseDown={e => { if (e.target === e.currentTarget) setModal(null) }}><section className="modal-card" role="dialog" aria-modal="true" aria-labelledby="settings-title"><div className="modal-heading"><div className="modal-icon"><Icon name="shield"/></div><div><h2 id="settings-title">网络设置</h2><p>配置本机身份与 OpenP2P 网络凭证</p></div><button className="icon-button" aria-label="关闭" onClick={() => setModal(null)}><Icon name="close"/></button></div><div className="modal-body"><label className="field-label" htmlFor="node-name">本机节点名称</label><input id="node-name" className="field-input" value={draft.nodeName} onChange={e => setDraft(prev => ({ ...prev, nodeName: e.target.value }))} placeholder="baka-node-workstation"/><span className="field-help">8–31 位，仅限小写英文字母、数字与连字符。</span><label className="field-label" htmlFor="token">OpenP2P Token</label><input id="token" className="field-input" type="password" value={draft.token} onChange={e => setDraft(prev => ({ ...prev, token: e.target.value }))} placeholder={state?.hasToken ? '已配置，留空以保持不变' : '从 console.openp2p.cn 获取'}/><span className="field-help">数字令牌由系统加密后保存在当前账户；不会显示或写入应用日志。</span><label className="field-label">OpenP2P 客户端</label><div className="client-picker"><div><strong>{state?.openP2pInstalled ? '客户端已就绪' : '尚未检测到客户端'}</strong><span>{draft.openP2pPath || '安装官方 Windows x64 版本，或选择已有可执行文件。'}</span></div><button className="secondary-button compact" onClick={() => void installOpenP2P()} disabled={busy}>{busy ? '处理中…' : '官方安装'}</button><button className="secondary-button compact" onClick={() => void pickOpenP2P()}>选择文件</button></div><label className="toggle-row"><span><strong>开机时启动</strong><small>让 Baka Remote 随 Windows 登录启动</small></span><input type="checkbox" checked={draft.startOnBoot} onChange={e => setDraft(prev => ({ ...prev, startOnBoot: e.target.checked }))}/><i className="switch"/></label></div><div className="modal-footer"><button className="secondary-button" onClick={() => setModal(null)}>取消</button><button className="primary-button" onClick={() => void saveSettings()} disabled={busy}>{busy ? '保存中…' : '保存设置'}</button></div></section></div>}
      {modal === 'add' && <div className="modal-backdrop" role="presentation" onMouseDown={e => { if (e.target === e.currentTarget) setModal(null) }}><section className="modal-card" role="dialog" aria-modal="true" aria-labelledby="add-title"><div className="modal-heading"><div className="modal-icon violet"><Icon name="devices"/></div><div><h2 id="add-title">添加远程设备</h2><p>创建已授权节点的服务端口映射配置</p></div><button className="icon-button" aria-label="关闭" onClick={() => setModal(null)}><Icon name="close"/></button></div><div className="modal-body"><div className="field-row"><div><label className="field-label" htmlFor="device-name">设备备注</label><input id="device-name" className="field-input" value={device.name} onChange={e => setDevice(v => ({ ...v, name: e.target.value }))} placeholder="例如：办公室电脑"/></div><div><label className="field-label" htmlFor="device-node">OpenP2P 节点名</label><input id="device-node" className="field-input" value={device.nodeName} onChange={e => setDevice(v => ({ ...v, nodeName: e.target.value }))} placeholder="8–31 位节点名称"/></div></div><div className="field-row"><div><label className="field-label" htmlFor="service">远程服务</label><select id="service" className="field-input" value={device.port === 3389 || device.port === 22 || device.port === 5900 || device.port === 32189 ? `${device.protocol}:${device.port}` : `custom:${device.protocol}`} onChange={e => { if (e.target.value.startsWith('custom:')) { setDevice(v => ({ ...v, protocol: e.target.value.split(':')[1], port: 0 })); return }; const [protocol, portValue] = e.target.value.split(':'); const port = Number(portValue); setDevice(v => ({ ...v, protocol, port, localPort: port === 3389 ? 13389 : port === 22 ? 10022 : port === 32189 ? 42189 : v.localPort })) }}><option value="tcp:3389">Windows 远程桌面 (TCP 3389)</option><option value="tcp:22">SSH (TCP 22)</option><option value="tcp:5900">VNC (TCP 5900)</option><option value="tcp:32189">Baka 内置桌面 (TCP 32189)</option><option value="custom:tcp">自定义 TCP 服务…</option></select></div><div><label className="field-label" htmlFor="protocol">传输协议</label><select id="protocol" className="field-input" value={device.protocol} onChange={e => setDevice(v => ({ ...v, protocol: e.target.value }))}><option value="tcp">TCP</option></select></div></div><div className="field-row"><div><label className="field-label" htmlFor="target-host">目标主机地址</label><input id="target-host" className="field-input" value={device.host} onChange={e => setDevice(v => ({ ...v, host: e.target.value }))} placeholder="127.0.0.1"/></div><div><label className="field-label" htmlFor="target-port">远程端口</label><input id="target-port" className="field-input" type="number" min="1" max="65535" value={device.port} onChange={e => setDevice(v => ({ ...v, port: Number(e.target.value) }))}/></div></div><div><label className="field-label" htmlFor="local-port">本地监听端口</label><input id="local-port" className="field-input" type="number" min="1024" max="65535" value={device.localPort} onChange={e => setDevice(v => ({ ...v, localPort: Number(e.target.value) }))}/><span className="field-help">连接后可在本机通过 127.0.0.1:{device.localPort || '—'} 访问映射服务。</span></div><div className="consent-note"><Icon name="shield" size={16}/>TCP 映射仅监听本机回环地址，不对局域网暴露。</div></div><div className="modal-footer"><button className="secondary-button" onClick={() => setModal(null)}>取消</button><button className="primary-button" onClick={() => void addPeer()} disabled={busy}>{busy ? '保存中…' : '保存设备'}</button></div></section></div>}
      {loading && <div className="loading-shade"><div className="loading-spinner"/><span>正在初始化安全工作区</span></div>}
    </div>
  )
}

function DeviceList({ peers, activeTunnel, onConnect, onDelete, busy, onAdd, emptyText }: { peers: main.Peer[]; activeTunnel?: main.TunnelStatus; onConnect: (peer: main.Peer) => void; onDelete: (id: string) => void; busy: boolean; onAdd: () => void; emptyText: string }) {
  if (!peers.length) return <div className="empty-state"><div className="empty-illustration"><div className="empty-orbit orbit-a"/><div className="empty-orbit orbit-b"/><div className="empty-computer"><Icon name="monitor" size={28}/></div><span className="empty-spark spark-a"/><span className="empty-spark spark-b"/></div><h3>这里还没有设备</h3><p>{emptyText}</p><button className="secondary-button" onClick={onAdd}><Icon name="plus" size={16}/>添加第一台设备</button></div>
   return <div className="device-list">{peers.map((peer, index) => { const running = Boolean(activeTunnel?.running && activeTunnel.peerNode === peer.nodeName); const connected = Boolean(running && activeTunnel?.connected); return <article key={peer.id} className={`device-row ${connected ? 'is-connected' : ''}`}><div className={`device-avatar avatar-${index % 4}`}><Icon name="monitor" size={21}/><i className={connected ? 'online-dot' : ''}/></div><div className="device-info"><strong>{peer.name}</strong><span><code>{peer.nodeName}</code><i>·</i>{peer.protocol.toUpperCase()} {peer.port}</span></div><div className="device-meta"><span className="device-kind">{peer.port === 32189 ? '内置桌面' : peer.port === 3389 ? '远程桌面' : peer.port === 22 ? 'SSH 服务' : 'TCP 服务'}</span><span className="device-local">127.0.0.1:{peer.localPort}</span></div><div className="device-connection"><span className={`device-state ${connected ? 'connected' : ''}`}><i/>{connected ? '已连接' : running ? '正在拨号' : '已保存'}</span></div><button className={`connect-button ${connected ? 'connected' : ''}`} disabled={busy || running} onClick={() => onConnect(peer)}>{connected ? '已连接' : running ? '连接中' : '连接'}{!running && <Icon name="arrow" size={14}/>}</button><button className="icon-button row-more" aria-label={`删除 ${peer.name}`} title="删除设备" onClick={() => onDelete(peer.id)}><Icon name="dots"/></button></article> })}</div>
}

export default App
