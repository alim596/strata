import { mount } from "svelte";
import "@fontsource/fraunces/500.css";
import "@fontsource/fraunces/600.css";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/600.css";
import "./app.css";
import App from "./App.svelte";

mount(App, { target: document.getElementById("app")! });
