import com.typesafe.config.Config;
import com.typesafe.config.ConfigFactory;
import com.typesafe.config.ConfigRenderOptions;
import java.util.LinkedHashMap;
import java.util.Map;

/** Prints the chain and network settings of each network as JSON. */
public final class NetworkParams {
  public static void main(String[] args) {
    Map<String, Object> out = new LinkedHashMap<>();
    out.put("referenceVersion", org.ergoplatform.Version.VersionString());

    Map<String, Object> heights = new LinkedHashMap<>();
    heights.put(
        "dataInputsUnique",
        org.ergoplatform.modifiers.mempool.ErgoTransaction$.MODULE$.DataInputsUniquenessHeight());
    heights.put(
        "rentDistinctOutputs",
        org.ergoplatform.settings.ValidationRules$.MODULE$
            .StorageRentDistinctOutputsActivationHeight());
    out.put("ruleActivationHeights", heights);

    Map<String, Object> networks = new LinkedHashMap<>();
    for (String name : new String[] {"mainnet", "testnet", "devnet"}) {
      Config cfg =
          ConfigFactory.defaultOverrides()
              .withFallback(ConfigFactory.parseResources(name + ".conf"))
              .withFallback(ConfigFactory.parseResources("application.conf"))
              .withFallback(ConfigFactory.defaultReference())
              .resolve();
      Map<String, Object> net = new LinkedHashMap<>();
      net.put("chain", cfg.getConfig("ergo.chain").root().unwrapped());
      net.put("blockIntervalMillis", cfg.getDuration("ergo.chain.blockInterval").toMillis());
      net.put("magicBytes", cfg.getIntList("scorex.network.magicBytes"));
      net.put("p2pAddress", cfg.getString("scorex.network.bindAddress"));
      net.put("knownPeers", cfg.getStringList("scorex.network.knownPeers"));
      net.put("apiAddress", cfg.getString("scorex.restApi.bindAddress"));
      if (cfg.hasPath("ergo.node.checkpoint")) {
        net.put("checkpoint", cfg.getConfig("ergo.node.checkpoint").root().unwrapped());
      }
      net.put("keepVersions", cfg.getInt("ergo.node.keepVersions"));
      net.put("blocksToKeep", cfg.getInt("ergo.node.blocksToKeep"));
      net.put("stateType", cfg.getString("ergo.node.stateType"));
      networks.put(name, net);
    }
    out.put("networks", networks);
    System.out.print(
        ConfigFactory.parseMap(out)
            .root()
            .render(ConfigRenderOptions.concise().setFormatted(true)));
  }
}
