package app.mobile.ui.common

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import app.mobile.agent.Failure

@Composable
fun Failure.message(): String = if (text == 0) reason else stringResource(text, detail)
