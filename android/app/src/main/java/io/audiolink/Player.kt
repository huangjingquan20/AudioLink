package io.audiolink

import android.app.*
import android.content.*
import android.media.*
import android.media.session.*
import android.net.*
import android.os.*
import org.webrtc.PeerConnectionFactory
import org.webrtc.audio.JavaAudioDeviceModule
import java.time.LocalDate

class Player : Service() {
    companion object {
        const val START = "start"
        const val STOP = "stop"
        const val PAUSE = "pause"
        const val PLAY = "play"
        const val FORGET = "forget"
        var running = false
        var message = "尚未连接"
        var fingerprint = ""
        var ip = ""
        var observed = ""
        var stats = ""
        var muted = false
        var total = 0L
    }

    private val prefs by lazy { getSharedPreferences("private", MODE_PRIVATE) }
    private val audio by lazy { getSystemService(AudioManager::class.java) }
    private val network by lazy { getSystemService(ConnectivityManager::class.java) }
    private val manager by lazy { getSystemService(NotificationManager::class.java) }
    private val main = Handler(Looper.getMainLooper())
    private val attrs = AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA)
        .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build()
    private val session by lazy { MediaSession(this, "AudioLink") }
    private var factory: PeerConnectionFactory? = null
    private var adm: JavaAudioDeviceModule? = null
    private var link: Link? = null
    private var raw = ""
    private var resume = false
    val paused get() = muted
    private var previousBytes = 0L
    private var previousTime = 0L
    private var state = "正在启动"
    private var monitored: Network? = null

    private val focus = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
        .setAudioAttributes(attrs).setWillPauseWhenDucked(true)
        .setOnAudioFocusChangeListener({ value ->
            when (value) {
                AudioManager.AUDIOFOCUS_GAIN -> if (resume) change(true)
                AudioManager.AUDIOFOCUS_LOSS -> change(false)
                else -> if (!paused) change(false, true)
            }
        }, main).build()

    private val noisy = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            if (prefs.getBoolean("guard", true)) change(false)
        }
    }
    private val devices = object : AudioDeviceCallback() {
        override fun onAudioDevicesRemoved(removedDevices: Array<out AudioDeviceInfo>) {
            if (running && prefs.getBoolean("guard", true) && removedDevices.any {
                it.isSink && it.type in setOf(AudioDeviceInfo.TYPE_BLUETOOTH_A2DP,
                    AudioDeviceInfo.TYPE_BLE_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES,
                    AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_USB_HEADSET)
            }) change(false)
        }
    }
    private val connectivity = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            if (monitored != network && running) {
                monitored = network
                ip = ""
                observed = ""
                link?.start()
            }
        }
        override fun onLost(network: Network) {
            if (network == monitored) {
                ip = ""
                observed = ""
                monitored = null
                status("网络已断开，等待重连")
            }
        }
    }

    override fun onCreate() {
        super.onCreate()
        running = true
        muted = true
        total = 0
        session.setCallback(object : MediaSession.Callback() {
            override fun onPlay() = change(true)
            override fun onPause() = change(false)
            override fun onStop() = finish("已断开")
            override fun onCustomAction(action: String, extras: Bundle?) { if (action == STOP) onStop() }
        })
        session.isActive = true
        manager.createNotificationChannel(NotificationChannel("link", "音频接收", NotificationManager.IMPORTANCE_LOW))
        startForeground(1, notification())
        val filter = IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY)
        if (Build.VERSION.SDK_INT >= 33) registerReceiver(noisy, filter, RECEIVER_NOT_EXPORTED)
        else registerReceiver(noisy, filter)
        audio.registerAudioDeviceCallback(devices, main)
        monitored = network.activeNetwork
        network.registerDefaultNetworkCallback(connectivity, main)
    }

    private fun notification(): Notification {
        fun action(name: String) = PendingIntent.getService(this, 0,
            Intent(this, Player::class.java).setAction(name), PendingIntent.FLAG_IMMUTABLE)
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, "link").setContentTitle("AudioLink")
            .setContentText(message).setSmallIcon(R.drawable.headphones)
            .setOngoing(true).setOnlyAlertOnce(true).setContentIntent(open)
            .setStyle(Notification.MediaStyle().setMediaSession(session.sessionToken).setShowActionsInCompactView(0, 1))
            .addAction(if (paused) android.R.drawable.ic_media_play else android.R.drawable.ic_media_pause,
                if (paused) "恢复" else "暂停", action(if (paused) PLAY else PAUSE))
            .addAction(android.R.drawable.ic_menu_close_clear_cancel, "断开", action(STOP)).build()
    }

    fun status(value: String) {
        state = value
        message = if (paused) "已暂停 · $state" else state
        val playback = if (paused) PlaybackState.STATE_PAUSED else PlaybackState.STATE_PLAYING
        session.setPlaybackState(PlaybackState.Builder().setState(playback, PlaybackState.PLAYBACK_POSITION_UNKNOWN, 1f)
            .setActions(PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE or PlaybackState.ACTION_PLAY_PAUSE or PlaybackState.ACTION_STOP)
            .addCustomAction(STOP, "断开", android.R.drawable.ic_menu_close_clear_cancel).build())
        manager.notify(1, notification())
    }

    private fun change(play: Boolean, temporary: Boolean = false) {
        resume = temporary
        muted = !play || audio.requestAudioFocus(focus) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED
        if (muted && !temporary) audio.abandonAudioFocusRequest(focus)
        adm?.setSpeakerMute(muted)
        link?.play(!muted)
        status(state)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            START -> runCatching {
                raw = intent.getStringExtra("pair") ?: prefs.getString("pair", null)!!
                val pair = Pairing(raw)
                val identity = Identity()
                fingerprint = identity.fingerprint
                if (factory == null) {
                    PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(this)
                        .setEnableInternalTracer(false).createInitializationOptions())
                    adm = JavaAudioDeviceModule.builder(this).setAudioAttributes(attrs)
                        .setUseStereoOutput(true).setEnableVolumeLogger(false).createAudioDeviceModule()
                    // ConnectivityManager can omit the tethering interface. Let native ICE
                    // enumerate local interfaces, including the phone hotspot.
                    val options = PeerConnectionFactory.Options().apply { disableNetworkMonitor = true }
                    factory = PeerConnectionFactory.builder().setOptions(options)
                        .setAudioDeviceModule(adm).createPeerConnectionFactory()
                }
                link?.stop()
                link = Link(factory!!, identity, pair, this)
                change(true)
                link!!.start()
            }.onFailure { finish("启动失败，请检查配对信息及系统密钥") }
            FORGET -> {
                prefs.edit().remove("pair").apply()
                runCatching { Identity().revoke() }
                fingerprint = ""
                ip = ""
                observed = ""
                finish("已解除本机配对，请同时在电脑撤销授权")
            }
            PAUSE -> if (link != null) change(false) else stopSelf()
            PLAY -> if (link != null) change(true) else stopSelf()
            else -> finish("已断开")
        }
        return START_NOT_STICKY
    }

    fun trusted() = raw == prefs.getString("pair", null)
    fun trust() = prefs.edit().putString("pair", raw).apply()
    fun expire() = finish("配对码已过期，请重新扫码")

    private fun finish(reason: String) {
        message = reason
        stopSelf()
    }

    fun resetMetrics() {
        stats = ""
        previousBytes = 0
        previousTime = 0
    }

    fun metrics(data: Map<String, Any>, rtt: Double?) {
        fun value(key: String) = (data[key] as? Number)?.toLong() ?: 0L
        val now = SystemClock.elapsedRealtime()
        val bytes = value("bytesReceived")
        val delta = (bytes - previousBytes).coerceAtLeast(0)
        val bitrate = if (previousTime > 0 && now > previousTime) "${delta * 8 / (now - previousTime)} kbps" else "—"
        previousTime = now
        previousBytes = bytes
        total += delta
        val today = LocalDate.now().toString()
        val dayBytes = if (today == prefs.getString("date", "")) prefs.getLong("bytes", 0L) else 0L
        prefs.edit().putString("date", today).putLong("bytes", dayBytes + delta).apply()
        val lost = value("packetsLost").coerceAtLeast(0)
        val all = value("packetsReceived") + lost
        val loss = if (all > 0) "%.2f%%".format(100.0 * lost / all) else "—"
        val delay = rtt?.let { "${(it * 1000).toInt()} ms" } ?: "—"
        stats = "Opus   $bitrate\n往返延迟   $delay     丢包   $loss\n" + "本次 %.2f MB     今日 %.2f MB".format(total / 1e6, (dayBytes + delta) / 1e6)
    }

    override fun onDestroy() {
        running = false
        muted = false
        resume = false
        network.unregisterNetworkCallback(connectivity)
        audio.unregisterAudioDeviceCallback(devices)
        unregisterReceiver(noisy)
        link?.stop()
        factory?.dispose()
        adm?.release()
        session.release()
        audio.abandonAudioFocusRequest(focus)
        stopForeground(STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }

    override fun onBind(intent: Intent?) = null
}
