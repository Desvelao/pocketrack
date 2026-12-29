package app.mobile.agent

import android.content.Context
import androidx.core.net.toUri
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import app.mobile.R
import dagger.hilt.android.qualifiers.ApplicationContext
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import javax.inject.Inject

/** The files that the user chose, by the text of their content address. */
interface Documents {
    /** The name and the size; 0 if the other app does not say. */
    fun describe(file: String): Pair<String, Long>
    fun read(file: String): InputStream
    /** Empties the file first. */
    fun write(file: String): OutputStream
    fun delete(file: String)
}

class AndroidDocuments @Inject constructor(@ApplicationContext private val context: Context) : Documents {
    override fun describe(file: String): Pair<String, Long> {
        val uri = file.toUri()
        val columns = arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        return runCatching {
            context.contentResolver.query(uri, columns, null, null, null)?.use {
                if (it.moveToFirst()) it.getString(0).orEmpty() to (if (it.isNull(1)) 0L else it.getLong(1)) else null
            }
        }.getOrNull() ?: (uri.lastPathSegment.orEmpty() to 0L)
    }

    override fun read(file: String): InputStream =
        context.contentResolver.openInputStream(file.toUri()) ?: throw AppFailure(R.string.error_file_open)

    // wt: a file that the user replaces may be longer than the new one.
    override fun write(file: String): OutputStream =
        context.contentResolver.openOutputStream(file.toUri(), "wt") ?: throw AppFailure(R.string.error_file_write)

    override fun delete(file: String) {
        DocumentsContract.deleteDocument(context.contentResolver, file.toUri())
    }
}
