# The reference node release that supplies expected values. Changing this tag and
# digest is the only edit needed to move to another release.
FROM ergoplatform/ergo:v6.0.8@sha256:83a58d1b48fa5a8b6412b99c1cb6ea34777039803eaf14b22be426cc4f3429aa AS reference

FROM eclipse-temurin:11-jdk
COPY --from=reference /home/ergo/ergo.jar /oracle/ergo.jar
WORKDIR /oracle
COPY *.java ./
RUN javac -cp ergo.jar -d classes *.java
ENTRYPOINT ["java", "-cp", "classes:ergo.jar"]
