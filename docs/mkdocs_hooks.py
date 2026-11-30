"""Keep server-friendly directory URLs while retaining Material offline search."""


def on_config(config):
    # Material's offline plugin disables directory URLs for file:// browsing.
    # AgentHive serves the site over HTTP and owns /docs/api/ as a stable path.
    config.use_directory_urls = True
    return config
