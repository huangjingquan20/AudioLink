package io.audiolink

import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Rect
import android.os.Looper
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MainActivityTest {
    private fun View.labels(): List<TextView> = when (this) {
        is TextView -> listOf(this)
        is ViewGroup -> (0 until childCount).flatMap { getChildAt(it).labels() }
        else -> emptyList()
    }

    private fun checkHome() {
        val controller = Robolectric.buildActivity(MainActivity::class.java).setup()
        fun checkLayout() {
            shadowOf(Looper.getMainLooper()).idle()
            val labels = controller.get().window.decorView.labels()
            val title = labels.first { it.text.toString() == "AudioLink" && it.isShown }
            val bounds = Rect()
            assertTrue(title.getGlobalVisibleRect(bounds))
            // Draw through the whole view hierarchy, including the window background.
            val root = controller.get().window.decorView
            val bitmap = Bitmap.createBitmap(root.width, root.height, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bitmap)
            root.draw(canvas)
            val pixels = IntArray(bounds.width() * bounds.height())
            bitmap.getPixels(pixels, 0, bounds.width(), bounds.left, bounds.top, bounds.width(), bounds.height())
            assertTrue("title not painted", pixels.count { it == title.currentTextColor } > 32)
            assertTrue("empty background", pixels.count { it != title.currentTextColor && it ushr 24 == 255 } > 32)
            bitmap.recycle()
            for (name in listOf("尚未连接", "扫码配对", "输入配对码")) {
                val control = labels.first { it.text.toString() == name }
                assertTrue(name, control.isShown && control.width > 0 && control.height > 0)
            }
        }
        checkLayout()
        controller.pause().stop().restart().start().resume().visible()
        checkLayout()
        controller.pause().stop().destroy()
    }

    @Test @Config(qualifiers = "notnight") fun lightAndResume() = checkHome()
    @Test @Config(qualifiers = "night") fun darkAndResume() = checkHome()

    @Test fun pairedStartupWaitsForLayout() {
        val app = RuntimeEnvironment.getApplication()
        app.getSharedPreferences("private", Context.MODE_PRIVATE).edit().putString("pair", "test").commit()
        val controller = Robolectric.buildActivity(MainActivity::class.java).create().start().resume()
        assertNull(shadowOf(app).nextStartedService)
        controller.visible()
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(Player.START, shadowOf(app).nextStartedService?.action)
        assertTrue(controller.get().window.decorView.labels().any { it.isShown && it.text.toString() == "连接" && it.isEnabled })
        controller.pause().stop().destroy()
    }
}
