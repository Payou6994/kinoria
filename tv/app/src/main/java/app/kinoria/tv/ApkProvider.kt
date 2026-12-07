package app.kinoria.tv

import android.content.ContentProvider
import android.content.ContentValues
import android.database.Cursor
import android.net.Uri
import android.os.ParcelFileDescriptor
import java.io.File
import java.io.FileNotFoundException

/**
 * Hands the system installer the update downloaded from the user's Kinoria server (ticket #239), read-only, through a
 * temporary permission on content://app.kinoria.tv.apk/kinoria-tv.apk. Only that one file: the provider is not
 * exported and serves nothing else.
 */
class ApkProvider : ContentProvider() {
    override fun onCreate() = true

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val ctx = context ?: throw FileNotFoundException()
        if (uri.lastPathSegment != FILE_NAME || mode != "r") throw FileNotFoundException(uri.toString())
        return ParcelFileDescriptor.open(file(ctx.cacheDir), ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun getType(uri: Uri) = "application/vnd.android.package-archive"
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?) = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?) = 0

    companion object {
        const val AUTHORITY = "app.kinoria.tv.apk"
        const val FILE_NAME = "kinoria-tv.apk"
        fun file(cacheDir: File) = File(File(cacheDir, "update").apply { mkdirs() }, FILE_NAME)
        val uri: Uri = Uri.parse("content://$AUTHORITY/$FILE_NAME")
    }
}
