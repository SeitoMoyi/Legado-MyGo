package legado_mygo.platform.cleartext

import dev.mygo.*
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.flow

// The implementation of package cleartext on Android. Implement the methods one
// at a time: each says it is unsupported until it does.

fun makeGreeter(): Greeter = AndroidGreeter()

private class AndroidGreeter : Greeter {
    override fun greet(name: String): String = throw NativeUnsupportedException()
}
