package app.mobile.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import app.mobile.R
import app.mobile.ui.host.HostScreen
import app.mobile.ui.images.ImagesScreen
import app.mobile.ui.servers.EditServerScreen
import app.mobile.ui.servers.FilesScreen
import app.mobile.ui.servers.ServerDetailScreen
import app.mobile.ui.servers.ServersScreen
import app.mobile.ui.settings.SettingsScreen
import app.mobile.ui.settings.StorageScreen
import app.mobile.ui.setup.SetupScreen
import app.mobile.ui.status.StatusScreen

private const val SETUP = "setup"
private const val SERVERS = "servers"
private const val IMAGES = "images"
private const val STATUS = "status"
private const val SETTINGS = "settings"
private const val ADD = "add"
private const val STORAGE = "storage"

/** @param showImages counts up when another app shared an image. */
@Composable
fun AppNavigation(setupDone: Boolean, showImages: Int = 0) {
    val nav = rememberNavController()
    val start = rememberSaveable { if (setupDone) SERVERS else SETUP } // stays when the setup finishes
    val entry by nav.currentBackStackEntryAsState()
    val route = entry?.destination?.route
    val tabs = route == SERVERS || route == IMAGES || route == STATUS || route == SETTINGS
    fun tab(to: String) = nav.navigate(to) {
        popUpTo(SERVERS) { saveState = true }
        launchSingleTop = true
        restoreState = true
    }
    var shown by rememberSaveable { mutableIntStateOf(0) }
    LaunchedEffect(showImages) {
        if (showImages > shown && setupDone) tab(IMAGES)
        shown = showImages
    }

    Column {
        NavHost(
            nav, start,
            Modifier.weight(1f).then(
                if (tabs) Modifier.consumeWindowInsets(WindowInsets.navigationBars) else Modifier.navigationBarsPadding(),
            ),
        ) {
            composable(SETUP) {
                val again = nav.previousBackStackEntry != null
                SetupScreen(
                    onFinish = {
                        if (again) nav.popBackStack() else nav.navigate(SERVERS) { popUpTo(SETUP) { inclusive = true } }
                    },
                    onBack = if (again) ({ nav.popBackStack() }) else null,
                )
            }
            composable(SERVERS) { ServersScreen({ nav.navigate("server/$it") }, { nav.navigate(ADD) }) }
            composable("server/{id}") {
                val id = it.arguments?.getString("id")
                ServerDetailScreen(
                    { nav.popBackStack() }, { compose -> nav.navigate(if (compose) "files/$id" else "edit/$id") },
                    { nav.navigate("host/$id") }, { tab(IMAGES) },
                )
            }
            composable(ADD) {
                EditServerScreen({ nav.popBackStack() }, { id -> nav.navigate("server/$id") { popUpTo(ADD) { inclusive = true } } }, { tab(IMAGES) })
            }
            composable("edit/{id}") { EditServerScreen({ nav.popBackStack() }, { nav.popBackStack() }, {}) }
            composable("files/{id}") { FilesScreen({ nav.popBackStack() }) }
            composable("host/{id}") { HostScreen({ nav.popBackStack() }) }
            composable(STORAGE) { StorageScreen({ nav.popBackStack() }) }
            composable(IMAGES) { ImagesScreen({ nav.navigate("server/$it") }) }
            composable(STATUS) { StatusScreen({ tab(IMAGES) }) }
            composable(SETTINGS) { SettingsScreen({ nav.navigate(SETUP) }, { nav.navigate(STORAGE) }, { tab(STATUS) }) }
        }
        if (tabs) {
            NavigationBar(containerColor = MaterialTheme.colorScheme.surface) {
                val colors = NavigationBarItemDefaults.colors(
                    selectedIconColor = MaterialTheme.colorScheme.onTertiary,
                    indicatorColor = MaterialTheme.colorScheme.tertiary,
                    selectedTextColor = MaterialTheme.colorScheme.primary,
                )
                listOf(
                    Triple(SERVERS, R.drawable.ic_list, R.string.nav_servers),
                    Triple(IMAGES, R.drawable.ic_box, R.string.nav_images),
                    Triple(STATUS, R.drawable.ic_status, R.string.nav_status),
                    Triple(SETTINGS, R.drawable.ic_gear, R.string.nav_settings),
                ).forEach { (to, icon, label) ->
                    NavigationBarItem(
                        route == to, { tab(to) }, { Icon(painterResource(icon), null) },
                        label = { Text(stringResource(label), style = MaterialTheme.typography.labelSmall) },
                        colors = colors,
                    )
                }
            }
        }
    }
}
