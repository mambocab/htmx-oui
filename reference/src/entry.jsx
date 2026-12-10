// Reference renderer bundle: upstream React Renderer + both component libraries.
import React from "react";
import { createRoot } from "react-dom/client";
import { Renderer } from "@openuidev/react-lang";
import { openuiLibrary, openuiChatLibrary } from "@openuidev/react-ui/genui-lib";
import { ThemeProvider, useThemeModePreference } from "@openuidev/react-ui";
window.__Ref = { React, createRoot, Renderer, ThemeProvider, useThemeModePreference, libraries: { default: openuiLibrary, chat: openuiChatLibrary } };
