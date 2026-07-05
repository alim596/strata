<script lang="ts">
  import Landing from "./components/Landing.svelte";
  import RepoView from "./components/RepoView.svelte";

  // hash routing: "" -> landing, "#/r/<id>" -> repo view
  let route = $state(location.hash);
  window.addEventListener("hashchange", () => (route = location.hash));

  const repoId = $derived(route.startsWith("#/r/") ? route.slice(4) : null);
</script>

{#if repoId}
  <RepoView id={repoId} />
{:else}
  <Landing />
{/if}
