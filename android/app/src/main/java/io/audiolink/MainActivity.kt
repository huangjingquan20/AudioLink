package io.audiolink

import android.app.Activity
import android.app.AlertDialog
import android.content.*
import android.content.res.Configuration
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.media.AudioManager
import android.net.*
import android.os.*
import android.view.*
import android.widget.*
import com.google.zxing.integration.android.IntentIntegrator

@Suppress("DEPRECATION")
class MainActivity : Activity() {
    private val prefs by lazy { getSharedPreferences("private", MODE_PRIVATE) }
    private val audio by lazy { getSystemService(AudioManager::class.java) }
    private val network by lazy { getSystemService(ConnectivityManager::class.java) }
    private val main = Handler(Looper.getMainLooper())
    private val dark get() = resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
    private val blue get() = Color.parseColor(if (dark) "#92C7FF" else "#145DB3")
    private fun dp(n: Int) = (n * resources.displayMetrics.density).toInt()
    private lateinit var update: Runnable
    private var autoConnectPending = false
    private val connectAfterDraw = Runnable {
        if (autoConnectPending && !isFinishing && !isDestroyed && !Player.running &&
            prefs.contains("pair") && prefs.getBoolean("auto", true)) {
            command(Player.START)
        }
        autoConnectPending = false
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        volumeControlStream = AudioManager.STREAM_MUSIC
        val body = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(20), dp(20), dp(30))
        }
        setContentView(ScrollView(this).apply {
            addView(body)
            if (Build.VERSION.SDK_INT >= 35) setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
                insets
            }
        })
        fun label(value: String, size: Int = 16, parent: LinearLayout = body) = TextView(this).apply {
            text = value
            textSize = size.toFloat()
            setPadding(0, dp(7), 0, dp(7))
            setLineSpacing(dp(5).toFloat(), 1f)
            parent.addView(this, -1, -2)
        }
        fun row() = LinearLayout(this).also { body.addView(it, -1, -2) }
        fun button(parent: LinearLayout, name: String, onTap: () -> Unit) = Button(this).apply {
            text = name
            setOnClickListener { onTap() }
            parent.addView(this, LinearLayout.LayoutParams(0, -2, 1f))
        }
        label("AudioLink", 30).setTextColor(blue)
        val panel = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(14), dp(18), dp(14))
            background = GradientDrawable().apply {
                cornerRadius = dp(22).toFloat()
                setColor(Color.parseColor(if (dark) "#192C43" else "#EAF3FF"))
            }
            body.addView(this, -1, -2)
        }
        val state = label(Player.message, 19, panel).apply { setTextColor(blue) }
        val stats = label("", 15, panel)
        val volume = label("", 15, panel)
        val seek = SeekBar(this).apply {
            max = audio.getStreamMaxVolume(AudioManager.STREAM_MUSIC)
            setOnSeekBarChangeListener(object : SeekBar.OnSeekBarChangeListener {
                override fun onStartTrackingTouch(bar: SeekBar) {}
                override fun onStopTrackingTouch(bar: SeekBar) {}
                override fun onProgressChanged(bar: SeekBar, v: Int, user: Boolean) {
                    if (user) audio.setStreamVolume(AudioManager.STREAM_MUSIC, v, 0)
                }
            })
            panel.addView(this, -1, dp(44))
        }
        val controls = row()
        val toggle = button(controls, "连接") { command(if (Player.running) Player.STOP else Player.START) }
        val pause = button(controls, "暂停") { command(if (Player.muted) Player.PLAY else Player.PAUSE) }
        val net = label("", 15)
        button(row(), "复制 STUN 公网 IPv4") {
            if (Player.ip.isEmpty()) toast("等待 STUN 检测")
            else getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("IP", Player.ip))
        }
        val key = label("", 15)
        val pairing = row()
        button(pairing, "扫码配对") {
            IntentIntegrator(this).setDesiredBarcodeFormats(IntentIntegrator.QR_CODE)
                .setPrompt("扫描自己电脑上的 AudioLink 二维码").setBeepEnabled(false).initiateScan()
        }
        button(pairing, "输入配对码") {
            val input = EditText(this).apply {
                hint = "粘贴完整配对 JSON"
                importantForAutofill = View.IMPORTANT_FOR_AUTOFILL_NO
            }
            AlertDialog.Builder(this).setTitle("手动配对").setView(input)
                .setNegativeButton("取消", null).setPositiveButton("下一步") { _, _ -> pair(input.text.toString().trim()) }.show()
        }
        fun setting(option: String, title: String) {
            body.addView(CheckBox(this).apply {
                text = title
                isChecked = prefs.getBoolean(option, true)
                setOnCheckedChangeListener { _, enabled -> prefs.edit().putBoolean(option, enabled).apply() }
            })
        }
        setting("guard", "耳机断开时自动暂停")
        setting("auto", "打开应用时自动连接已配对电脑")
        val forget = button(row(), "取消配对") {
            AlertDialog.Builder(this).setMessage("删除本机绑定及身份密钥？电脑端也需要撤销授权。")
                .setNegativeButton("取消", null).setPositiveButton("删除") { _, _ -> command(Player.FORGET) }.show()
        }
        label("仅使用 UDP 直连，无 TURN。请在电脑核实 DIRECT 规则。流量按音频载荷估算，暂停时仍接收数据。", 13)

        update = object : Runnable {
            override fun run() {
                val paired = prefs.contains("pair")
                state.text = Player.message
                stats.text = Player.stats.ifBlank { if (paired) "我的电脑 · 已配对" else "扫描电脑二维码开始配对" }
                val v = audio.getStreamVolume(AudioManager.STREAM_MUSIC)
                seek.progress = v
                volume.text = "媒体音量   ${100 * v / seek.max.coerceAtLeast(1)}%"
                toggle.isEnabled = Player.running || paired
                toggle.text = if (Player.running) "断开" else "连接"
                pause.isEnabled = Player.running
                pause.text = if (Player.muted) "恢复" else "暂停"
                net.text = try { networkInfo() } catch (_: SecurityException) { "无法读取网络状态" }
                key.text = if (Player.fingerprint.isEmpty()) "设备配对" else "手机指纹    ${Player.fingerprint}"
                pairing.visibility = if (paired) View.GONE else View.VISIBLE
                forget.isEnabled = paired || Player.fingerprint.isNotEmpty()
                main.postDelayed(this, 750)
            }
        }
        autoConnectPending = savedInstanceState == null && !Player.running &&
            prefs.contains("pair") && prefs.getBoolean("auto", true)
    }

    private fun pair(text: String) {
        val info = runCatching { Pairing(text) }.getOrNull() ?: return toast("配对码格式错误")
        if (!info.validNow()) return toast("配对码已过期")
        AlertDialog.Builder(this).setTitle("确认自己的服务器")
            .setMessage("${info.url}\n${info.stun}\n\n仅与自己的电脑配对。在电脑上确认前请逐字核对手机指纹。")
            .setPositiveButton("连接") { _, _ -> command(Player.START, text) }.setNegativeButton("取消", null).show()
    }

    private fun command(action: String, pair: String? = null) {
        autoConnectPending = false
        try {
            startForegroundService(Intent(this, Player::class.java).setAction(action).putExtra("pair", pair))
        } catch (_: IllegalStateException) {
            Player.message = "系统限制后台启动，请返回应用点击连接"
            return
        } catch (_: SecurityException) {
            Player.message = "无法启动播放服务，请检查系统权限"
            return
        }
        if (action == Player.START && Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(arrayOf(android.Manifest.permission.POST_NOTIFICATIONS), 2)
        }
    }

    private fun networkInfo(): String {
        val current = network.activeNetwork
        val caps = network.getNetworkCapabilities(current)
        val type = when {
            caps == null -> "离线"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) -> "VPN"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "移动网络"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "Wi-Fi"
            else -> "其他网络"
        }
        val ipv6 = current?.let(network::getLinkProperties)?.linkAddresses?.map { it.address }
            ?.firstOrNull { it is java.net.Inet6Address && (it.address[0].toInt() and 0xe0) == 0x20 }
        return "$type   ·   STUN IPv4   ${Player.ip.ifEmpty { "—" }}\n信令出口   ${Player.observed.ifEmpty { "—" }}" +
            (ipv6?.let { "\n本机全局 IPv6   ${it.hostAddress}" } ?: "")
    }

    private fun toast(value: String) = Toast.makeText(this, value, Toast.LENGTH_LONG).show()
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        IntentIntegrator.parseActivityResult(requestCode, resultCode, data)?.contents?.let(::pair)
    }
    // Keep Keystore and native WebRTC initialization out of the first frame.
    private val firstFrame = object : ViewTreeObserver.OnPreDrawListener {
        override fun onPreDraw(): Boolean {
            window.decorView.viewTreeObserver.removeOnPreDrawListener(this)
            main.post(connectAfterDraw)
            return true
        }
    }

    override fun onResume() {
        super.onResume()
        update.run()
        if (autoConnectPending) window.decorView.viewTreeObserver.addOnPreDrawListener(firstFrame)
    }

    override fun onPause() {
        window.decorView.viewTreeObserver.removeOnPreDrawListener(firstFrame)
        main.removeCallbacks(connectAfterDraw)
        main.removeCallbacks(update)
        super.onPause()
    }
}
