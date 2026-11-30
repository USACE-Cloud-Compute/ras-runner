FROM ghcr.io/usace-cloud-compute/cc-hdf5-ras-base:v2.2.0

ENV GOROOT=/go
ENV GOPATH=/src/go
ENV PATH=/go/bin:$PATH
ENV RAS_LIB_PATH=/ras/libs:/ras/libs/mkl:/ras/libs/rhel_8
ENV LD_LIBRARY_PATH=$RAS_LIB_PATH:/usr/local/lib64:/usr/local/lib

#names specific to artifacts downloaded from cloud-wat-resources on the HEC Nexus.  Replace version number in all args. Currently available 610,631,641. -bbb 20240229
ARG RAS_DEPLOYMENT=EngineOnly
ARG RAS_VERSION=HEC-RAS_641_Linux
ARG RAS_ARCHIVE=${RAS_VERSION}_${RAS_DEPLOYMENT}.zip
ARG NEXUS_RAS_URL=https://www.hec.usace.army.mil/nexus/repository/cloud-wat-resources/ras/${RAS_ARCHIVE}
ARG GOVERSION=1.27.4
ARG GOBINARCH=linux-amd64

RUN mkdir -p /ras/libs
RUN mkdir -p /ras/bin
RUN yum -y update &&\ 
    yum -y install git &&\
    yum -y install gcc &&\
    yum -y install make
#download RAS and put the file in the right place. Give them permissions to execute
RUN wget ${NEXUS_RAS_URL} &&\ 
    unzip ${RAS_ARCHIVE} &&\
    mv /${RAS_VERSION}_${RAS_DEPLOYMENT}/libs /ras &&\
    mv /${RAS_VERSION}_${RAS_DEPLOYMENT}/bin /ras &&\
    chmod -R +x /ras/* &&\
    wget https://go.dev/dl/go${GOVERSION}.${GOBINARCH}.tar.gz -P / &&\
    tar -xvzf go${GOVERSION}.${GOBINARCH}.tar.gz -C / &&\
    mkdir -p /sim/model





